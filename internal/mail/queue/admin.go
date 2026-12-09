package queue

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// What administrators do with the queue (#176): list what waits, try a
// message again now, take one out. Who may is decided by the control
// plane; this only takes care of deliveries running at the time.

// ErrBusy: the message is being delivered right now.
var ErrBusy = errors.New("the message is being delivered right now")

// List returns every message still waiting, the oldest first, with its
// pending recipients.
func (q *Queue) List(ctx context.Context) ([]storage.QueuedMessage, error) {
	return q.opts.Store.QueueList(ctx)
}

// Message returns a waiting message with its pending recipients;
// storage.ErrNoMessage when there is none.
func (q *Queue) Message(ctx context.Context, id string) (storage.QueuedMessage, error) {
	m, err := q.opts.Store.QueueMessage(ctx, id)
	if err != nil {
		return storage.QueuedMessage{}, err
	}
	m.Rcpts = slices.DeleteFunc(m.Rcpts, func(r storage.QueuedRcpt) bool { return r.State != storage.RcptPending })
	if len(m.Rcpts) == 0 {
		return storage.QueuedMessage{}, storage.ErrNoMessage
	}
	return m, nil
}

// inflightFor tells whether a delivery of message id runs, to domain (any
// domain when "").
func (q *Queue) inflightFor(id, domain string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for k := range q.inflight {
		if k.id == id && (domain == "" || k.domain == domain) {
			return true
		}
	}
	return false
}

// RetryNow makes the pending recipients of message id due now (only those
// of domain, when set) and starts looking. Recipients being delivered at
// the time are left to that attempt. It returns how many recipients will
// be tried.
func (q *Queue) RetryNow(ctx context.Context, id, domain string) (int, error) {
	m, err := q.Message(ctx, id)
	if err != nil {
		return 0, err
	}
	now := q.now()
	n := 0
	seen := map[string]bool{}
	for _, r := range m.Rcpts {
		if seen[r.Domain] || (domain != "" && r.Domain != domain) {
			continue
		}
		seen[r.Domain] = true
		if q.inflightFor(id, r.Domain) {
			continue
		}
		// The administrator asks for a real try (the receiving side may
		// have fixed something): forget that the domain's servers could
		// not be reached, or the try would be put off without connecting.
		q.setDomainDown(r.Domain, false)
		c, err := q.opts.Store.QueueRetryAt(ctx, id, r.Domain, now)
		if err != nil {
			return n, err
		}
		n += c
		q.log.Info("mail queue: retry now", "queue_id", id, "domain", r.Domain, "recipients", c)
	}
	if n > 0 {
		q.Kick()
	}
	return n, nil
}

// Remove takes message id out of the queue. With bounce, the sender gets
// a delivery status notification for the recipients still pending, as if
// delivery had failed for good. ErrBusy while a delivery of it runs;
// storage.ErrNoMessage when it is not waiting.
func (q *Queue) Remove(ctx context.Context, id string, bounce bool) error {
	m, err := q.Message(ctx, id)
	if err != nil {
		return err
	}
	if q.inflightFor(id, "") {
		return ErrBusy
	}
	var header []byte
	if bounce {
		if f, err := q.opts.Store.OpenQueued(m); err == nil {
			header = readHeader(f)
			f.Close()
		}
	}
	if err := q.opts.Store.QueueRemove(ctx, id); err != nil {
		return err
	}
	q.log.Info("mail queue: removed", "queue_id", id, "domains", rcptDomains(m.Rcpts), "recipients", len(m.Rcpts), "bounce", bounce)
	if !bounce {
		return nil
	}
	failed := make([]Failure, 0, len(m.Rcpts))
	for _, r := range m.Rcpts {
		diag := "the administrator of the mail server took the message out of the queue"
		if r.LastError != "" {
			diag += "; the last answer was: " + r.LastError
		}
		failed = append(failed, Failure{Recipient: r.Address, Status: "5.0.0", Diagnostic: diag})
	}
	q.sendBounce(withQueueID(ctx, id), m.Sender, m.StorageID, header, m.Created, failed)
	return nil
}

// rcptDomains are the distinct domains of rcpts, in their order.
func rcptDomains(rcpts []storage.QueuedRcpt) []string {
	var out []string
	for _, r := range rcpts {
		if !slices.Contains(out, r.Domain) {
			out = append(out, r.Domain)
		}
	}
	return out
}

type queueIDKey struct{}

// withQueueID carries the id of the message a bounce is about, for the
// log.
func withQueueID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, queueIDKey{}, id)
}

// queueIDAttr is the queue id withQueueID put in ctx, as a log attribute
// (empty when there is none).
func queueIDAttr(ctx context.Context) slog.Attr {
	id, _ := ctx.Value(queueIDKey{}).(string)
	return slog.String("queue_id", id)
}

// failureDomains are the distinct recipient domains of failed.
func failureDomains(failed []Failure) []string {
	var out []string
	for _, f := range failed {
		if _, d, ok := strings.Cut(f.Recipient, "@"); ok && !slices.Contains(out, strings.ToLower(d)) {
			out = append(out, strings.ToLower(d))
		}
	}
	return out
}
