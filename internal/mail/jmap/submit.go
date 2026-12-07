package jmap

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"io"
	"maps"
	netmail "net/mail"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-message/textproto"
	"github.com/emersion/go-smtp"

	"github.com/ownlabs-dev/ownmail/internal/mail/client"
	"github.com/ownlabs-dev/ownmail/internal/mail/directory"
	"github.com/ownlabs-dev/ownmail/internal/mail/submission"
)

type mailAddr = netmail.Address

// ---- identities ----

// Identities of an account are the addresses the signed-in mailbox may
// send from it: its address and aliases (send as), or the address it may
// send on behalf of.

type identity struct {
	email, name string
}

func identityID(email string) string {
	return "i" + base64.RawURLEncoding.EncodeToString([]byte(email))
}

func (c *call) identities(a account) []identity {
	cl := client.New(c.h.o.Backend, c.s.g, client.Options{})
	boxes, err := cl.Mailboxes(c.ctx)
	if err != nil {
		return nil
	}
	var out []identity
	for _, b := range boxes {
		if b.Address != a.box.Address {
			continue
		}
		for _, addr := range append(slices.Clone(b.SendAs), b.SendOnBehalf...) {
			out = append(out, identity{email: addr, name: b.DisplayName})
		}
	}
	slices.SortFunc(out, func(x, y identity) int {
		// the mailbox's own address first
		if (x.email == a.box.Address) != (y.email == a.box.Address) {
			if x.email == a.box.Address {
				return -1
			}
			return 1
		}
		return strings.Compare(x.email, y.email)
	})
	return out
}

func identityState(list []identity, signature string) string {
	var b strings.Builder
	b.WriteString(signature + "\x00")
	for _, i := range list {
		b.WriteString(i.email + "\x00" + i.name + "\x00")
	}
	return hashState(b.String())
}

func identityGet(c *call, raw json.RawMessage) (any, error) {
	var args getArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	ids := c.identities(a)
	// The signature is the signed-in person's: they write, whichever
	// address they send as.
	sig := c.signature()
	list, notFound := []any{}, []string{}
	obj := func(i identity) map[string]any {
		return props(map[string]any{"id": identityID(i.email), "name": i.name, "email": i.email, "replyTo": nil,
			"bcc": nil, "textSignature": sig, "htmlSignature": signatureHTML(sig), "mayDelete": false}, args.Properties)
	}
	if args.IDs == nil {
		for _, i := range ids {
			list = append(list, obj(i))
		}
	} else {
		for _, id := range *args.IDs {
			found := false
			for _, i := range ids {
				if identityID(i.email) == id {
					list = append(list, obj(i))
					found = true
				}
			}
			if !found {
				notFound = append(notFound, id)
			}
		}
	}
	return map[string]any{"accountId": a.id(), "state": identityState(ids, sig), "list": list, "notFound": notFound}, nil
}

// signature is the signed-in person's signature ("" when it cannot be
// read: identities stay usable without it).
func (c *call) signature() string {
	sig, err := c.h.o.Backend.Store().Signature(c.ctx, c.s.me.StorageID)
	if err != nil {
		c.h.log.Error("jmap: read signature", "err", err)
		return ""
	}
	return sig
}

// signatureHTML is a plain-text signature as HTML: escaped, line ends as
// <br>.
func signatureHTML(sig string) string {
	if sig == "" {
		return ""
	}
	return strings.ReplaceAll(html.EscapeString(sig), "\n", "<br>")
}

func identityChanges(c *call, raw json.RawMessage) (any, error) {
	var args changesArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	st := identityState(c.identities(a), c.signature())
	if args.SinceState != st {
		return nil, errCannotCalc
	}
	return changesResponse{AccountID: a.id(), OldState: st, NewState: st, Created: []string{}, Updated: []string{}, Destroyed: []string{}}, nil
}

func identitySet(c *call, raw json.RawMessage) (any, error) {
	var args setArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	st := identityState(c.identities(a), c.signature())
	res := newSetResponse(a.id(), st)
	res.NewState = st
	why := forbidden("the addresses you may send from are set by the administration")
	for cid := range args.Create {
		res.NotCreated[cid] = why
	}
	for id := range args.Update {
		res.NotUpdated[id] = why
	}
	for _, id := range args.Destroy {
		res.NotDestroyed[id] = why
	}
	return res, nil
}

// ---- submissions ----

// Messages are sent at once and not kept as EmailSubmission objects: they
// cannot be cancelled, and /get finds none.

const submissionState = "0"

func submissionGet(c *call, raw json.RawMessage) (any, error) {
	var args getArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	notFound := []string{}
	if args.IDs != nil {
		notFound = append(notFound, *args.IDs...)
	}
	return map[string]any{"accountId": a.id(), "state": submissionState, "list": []any{}, "notFound": notFound}, nil
}

func submissionChanges(c *call, raw json.RawMessage) (any, error) {
	var args changesArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	if args.SinceState != submissionState {
		return nil, errCannotCalc
	}
	return changesResponse{AccountID: a.id(), OldState: submissionState, NewState: submissionState,
		Created: []string{}, Updated: []string{}, Destroyed: []string{}}, nil
}

func submissionQuery(c *call, raw json.RawMessage) (any, error) {
	var args queryArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	res := map[string]any{"accountId": a.id(), "queryState": submissionState, "canCalculateChanges": false, "position": 0, "ids": []string{}}
	if args.CalculateTotal {
		res["total"] = 0
	}
	return res, nil
}

type submissionArgs struct {
	setArgs
	OnSuccessUpdateEmail  map[string]map[string]json.RawMessage `json:"onSuccessUpdateEmail"`
	OnSuccessDestroyEmail []string                              `json:"onSuccessDestroyEmail"`
}

func submissionSet(c *call, raw json.RawMessage) (any, error) {
	var args submissionArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	if err := args.check(); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	if args.IfInState != nil && *args.IfInState != submissionState {
		return nil, &methodError{Type: "stateMismatch"}
	}
	res := newSetResponse(a.id(), submissionState)
	res.NewState = submissionState
	sentEmail := map[string]string{} // submission id → email id
	for _, cid := range slices.Sorted(maps.Keys(args.Create)) {
		id, emailID, obj, se := c.submit(a, args.Create[cid])
		if se != nil {
			res.NotCreated[cid] = se
			continue
		}
		c.created[cid] = id
		sentEmail[id] = emailID
		res.Created[cid] = obj
	}
	why := forbidden("sent messages cannot be changed or cancelled")
	for id := range args.Update {
		res.NotUpdated[id] = why
	}
	for _, id := range args.Destroy {
		res.NotDestroyed[id] = notFound()
	}
	// Implicit Email/set for the messages that went out.
	follow := setArgs{AccountID: a.id(), Update: map[string]map[string]json.RawMessage{}}
	for ref, patch := range args.OnSuccessUpdateEmail {
		if eid, ok := sentEmail[c.resolveID(ref)]; ok {
			follow.Update[eid] = patch
		}
	}
	for _, ref := range args.OnSuccessDestroyEmail {
		if eid, ok := sentEmail[c.resolveID(ref)]; ok {
			follow.Destroy = append(follow.Destroy, eid)
		}
	}
	if len(follow.Update) > 0 || len(follow.Destroy) > 0 {
		r, err := c.emailSetIn(a, follow)
		if err != nil {
			return nil, err
		}
		b, _ := json.Marshal(r)
		c.out = append(c.out, invocation{Name: "Email/set", Args: b, ID: c.id})
	}
	return res, nil
}

// submit sends one Email.
func (c *call) submit(a account, raw json.RawMessage) (id, emailID string, obj map[string]any, se *setError) {
	var in struct {
		IdentityID string `json:"identityId"`
		EmailID    string `json:"emailId"`
		Envelope   *struct {
			MailFrom struct {
				Email string `json:"email"`
			} `json:"mailFrom"`
			RcptTo []struct {
				Email string `json:"email"`
			} `json:"rcptTo"`
		} `json:"envelope"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return "", "", nil, invalidProps("the submission is not valid")
	}
	sender := c.h.o.Backend.Sender()
	if sender == nil {
		return "", "", nil, forbidden("sending is not possible on this server")
	}
	var ident *identity
	for _, i := range c.identities(a) {
		if identityID(i.email) == in.IdentityID {
			ident = &i
		}
	}
	if ident == nil {
		return "", "", nil, invalidProps("there is no such identity", "identityId")
	}
	emailID = c.resolveID(in.EmailID)
	row, ok := emailRow(emailID)
	if !ok {
		return "", "", nil, invalidProps("there is no such Email", "emailId")
	}
	store := c.h.o.Backend.Store()
	items, err := store.MailItems(c.ctx, a.sid(), []string{row}, a.reader)
	if err != nil || len(items) != 1 {
		return "", "", nil, invalidProps("there is no such Email", "emailId")
	}
	dir := c.s.dir
	limit := dir.Limits().MaxMessageBytes
	if limit > 0 && items[0].Size > limit {
		return "", "", nil, &setError{Type: "tooLarge", Description: "The message is too large."}
	}
	f, err := store.Open(items[0].Message)
	if err != nil {
		return "", "", nil, invalidProps("there is no such Email", "emailId")
	}
	msg, err := io.ReadAll(io.LimitReader(f, maxScanBytes))
	f.Close()
	if err != nil {
		return "", "", nil, &setError{Type: "serverFail"}
	}
	br := bufio.NewReader(bytes.NewReader(msg))
	h, err := textproto.ReadHeader(br)
	if err != nil {
		return "", "", nil, invalidProps("the Email cannot be read", "emailId")
	}
	fromList := asAddresses(strings.Join(rawValues(h, "From"), ","))
	if len(fromList) != 1 || !strings.EqualFold(fromList[0].Email, ident.email) {
		return "", "", nil, &setError{Type: "forbiddenFrom", Description: "the message's sender must be the identity's address"}
	}
	env := submission.Envelope{From: ident.email}
	if in.Envelope != nil {
		env.From = in.Envelope.MailFrom.Email
		for _, r := range in.Envelope.RcptTo {
			env.To = append(env.To, r.Email)
		}
	} else {
		for _, key := range []string{"To", "Cc", "Bcc"} {
			for _, raw := range rawValues(h, key) {
				for _, ad := range asAddresses(raw) {
					addr := directory.Normalize(ad.Email)
					if addr != "" && !slices.Contains(env.To, addr) {
						env.To = append(env.To, addr)
					}
				}
			}
		}
	}
	if len(env.To) == 0 {
		return "", "", nil, &setError{Type: "noRecipients", Description: "Name at least one recipient."}
	}
	if c.diskFull() {
		return "", "", nil, &setError{Type: "forbiddenToSend", Description: "The server is short of storage; try again later."}
	}
	// What goes out has no Bcc field (the recipients are in the envelope).
	h.Del("Bcc")
	var out bytes.Buffer
	if err := textproto.WriteHeader(&out, h); err != nil {
		return "", "", nil, &setError{Type: "serverFail"}
	}
	io.Copy(&out, br)
	via := submission.Via{From: c.s.client, With: "HTTPS (JMAP)"}
	err = sender.Send(c.ctx, *c.s.me, env, &out, via)
	if err != nil {
		var smtpErr *smtp.SMTPError
		if errors.As(err, &smtpErr) {
			switch {
			case errors.Is(err, submission.ErrMessageTooLarge):
				return "", "", nil, &setError{Type: "tooLarge", Description: smtpErr.Message}
			case smtpErr.Code == 452 && strings.Contains(strings.ToLower(smtpErr.Message), "recipients"):
				return "", "", nil, &setError{Type: "tooManyRecipients", Description: smtpErr.Message}
			case smtpErr.EnhancedCode[1] == 1:
				return "", "", nil, &setError{Type: "invalidRecipients", Description: smtpErr.Message}
			}
			return "", "", nil, &setError{Type: "forbiddenToSend", Description: smtpErr.Message}
		}
		c.h.log.Error("jmap: send", "err", err)
		return "", "", nil, &setError{Type: "serverFail"}
	}
	id = "s" + randomID()
	return id, emailID, map[string]any{"id": id, "undoStatus": "final", "sendAt": c.h.o.Now().UTC().Format(time.RFC3339),
		"threadId": items[0].Thread}, nil
}
