package control

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

// The outgoing queue for administrators (#176): what waits to be sent,
// to whom, since when, how often it was tried and what the receiving
// server answered last; never the content. Admins of the whole server see
// every message; admins of some domains only those sent from their
// domains (forwarded mail and delivery reports belong to no domain). Access
// tokens may read it; trying again now and removing a message are changes
// (needMailWrite) and recorded in the activity log.

// MailQueue is what OwnMail needs from the mail service for it;
// *config.Client satisfies it.
type MailQueue interface {
	Queue(ctx context.Context, senderDomains []string) (config.QueueList, error)
	QueuedMessage(ctx context.Context, id string) (config.QueuedMessage, error)
	RetryQueue(ctx context.Context, r config.QueueRetry) (config.QueueRetried, error)
	RemoveQueued(ctx context.Context, r config.QueueRemove) error
}

var _ MailQueue = (*config.Client)(nil)

func (s *Service) queueService() (MailQueue, error) {
	if s.mail == nil {
		return nil, coded(Conflict, "mail_service_down", "the mail service is not running")
	}
	m, ok := s.mail.(MailQueue)
	if !ok {
		return nil, coded(Conflict, "no_queue_list", "this mail service cannot list what waits to be sent")
	}
	return m, nil
}

// MailQueueList lists the messages waiting to be sent that the actor may
// see, the oldest first (at most config.MaxQueueList of Total).
func (s *Service) MailQueueList(ctx context.Context, a Actor) (config.QueueList, error) {
	if err := needMailRead(a); err != nil {
		return config.QueueList{}, err
	}
	if !a.Admin && len(a.domains) == 0 {
		return config.QueueList{Messages: []config.QueuedMessage{}}, nil
	}
	m, err := s.queueService()
	if err != nil {
		return config.QueueList{}, err
	}
	var from []string // all
	if !a.Admin {
		from = a.domains
	}
	l, err := m.Queue(ctx, from)
	if err != nil {
		return config.QueueList{}, transferError(err, "the list of waiting mail")
	}
	// The mail service filters already; checked again here, where
	// permissions live.
	out := config.QueueList{Messages: make([]config.QueuedMessage, 0, len(l.Messages)), Total: l.Total}
	for _, qm := range l.Messages {
		if a.Admin || qm.SenderDomain != "" && a.seesDomain(qm.SenderDomain) {
			out.Messages = append(out.Messages, qm)
		}
	}
	return out, nil
}

var errNotQueued = coded(NotFound, "not_queued", "this message is not waiting to be sent: it was sent or removed meanwhile")

// queuedMessage returns a waiting message the actor may see; others answer
// NotFound like missing ones.
func (s *Service) queuedMessage(ctx context.Context, a Actor, m MailQueue, id string) (config.QueuedMessage, error) {
	if id == "" || len(id) > 64 {
		return config.QueuedMessage{}, errNotQueued
	}
	qm, err := m.QueuedMessage(ctx, id)
	var ce *config.Error
	if errors.As(err, &ce) && (ce.Status == http.StatusNotFound || ce.Status == http.StatusBadRequest) {
		return config.QueuedMessage{}, errNotQueued
	}
	if err != nil {
		return config.QueuedMessage{}, transferError(err, "the waiting message")
	}
	if !a.Admin && (qm.SenderDomain == "" || !a.seesDomain(qm.SenderDomain)) {
		return config.QueuedMessage{}, errNotQueued
	}
	return qm, nil
}

// queueWrite checks that the actor may change the queue and returns the
// mail service.
func (s *Service) queueWrite(a Actor) (MailQueue, error) {
	if err := needMailWrite(a); err != nil {
		return nil, err
	}
	return s.queueService()
}

// RetryQueuedMessage tries a waiting message again now, to all its
// recipients still waiting.
func (s *Service) RetryQueuedMessage(ctx context.Context, a Actor, id string) (config.QueueRetried, error) {
	m, err := s.queueWrite(a)
	if err != nil {
		return config.QueueRetried{}, err
	}
	qm, err := s.queuedMessage(ctx, a, m, id)
	if err != nil {
		return config.QueueRetried{}, err
	}
	res, err := m.RetryQueue(ctx, config.QueueRetry{ID: qm.ID})
	if err != nil {
		return config.QueueRetried{}, queueError(err, "trying again")
	}
	s.record(ctx, a, "mail.queue.retried", qm.Sender, "to "+strings.Join(recipientDomains(qm), ", ")+", queue id "+qm.ID)
	return res, nil
}

// RetryQueueDomain tries every waiting message to a recipient domain again
// now that the actor may see (e.g. once the receiving side fixed
// something).
func (s *Service) RetryQueueDomain(ctx context.Context, a Actor, domain string) (config.QueueRetried, error) {
	m, err := s.queueWrite(a)
	if err != nil {
		return config.QueueRetried{}, err
	}
	d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	if !config.ValidDomain(d) {
		return config.QueueRetried{}, coded(Invalid, "domain_invalid", `"{domain}" is not a valid domain name; enter one like example.com`, "domain", domain)
	}
	r := config.QueueRetry{Domain: d, AnySender: a.Admin}
	if !a.Admin {
		if len(a.domains) == 0 {
			return config.QueueRetried{}, nil
		}
		r.SenderDomains = a.domains
	}
	res, err := m.RetryQueue(ctx, r)
	if err != nil {
		return config.QueueRetried{}, queueError(err, "trying again")
	}
	s.record(ctx, a, "mail.queue.retried-domain", d, strconv.Itoa(res.Messages)+" messages")
	return res, nil
}

// RemoveQueuedMessage takes a waiting message out of the queue; with
// bounce, its sender gets a report that it was not delivered.
func (s *Service) RemoveQueuedMessage(ctx context.Context, a Actor, id string, bounce bool) error {
	m, err := s.queueWrite(a)
	if err != nil {
		return err
	}
	qm, err := s.queuedMessage(ctx, a, m, id)
	if err != nil {
		return err
	}
	if err := m.RemoveQueued(ctx, config.QueueRemove{ID: qm.ID, Bounce: bounce}); err != nil {
		return queueError(err, "removing the message")
	}
	detail := "to " + strings.Join(recipientDomains(qm), ", ") + ", queue id " + qm.ID
	if bounce {
		detail += ", sender told"
	}
	s.record(ctx, a, "mail.queue.removed", qm.Sender, detail)
	return nil
}

func queueError(err error, what string) error {
	var ce *config.Error
	if errors.As(err, &ce) {
		switch ce.Status {
		case http.StatusNotFound:
			return errNotQueued
		case http.StatusConflict:
			return coded(Conflict, "queue_busy", "this message is being delivered right now; try again in a moment")
		}
	}
	return transferError(err, what)
}

// recipientDomains are the distinct recipient domains of qm.
func recipientDomains(qm config.QueuedMessage) []string {
	var out []string
	seen := map[string]bool{}
	for _, r := range qm.Recipients {
		if !seen[r.Domain] {
			seen[r.Domain] = true
			out = append(out, r.Domain)
		}
	}
	return out
}
