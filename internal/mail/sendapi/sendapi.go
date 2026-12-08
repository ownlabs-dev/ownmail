// Package sendapi is the sending endpoint of the mail host, for a person's
// own programs (a web shop, a script) that send mail and cannot or should
// not use SMTP:
//
//	POST https://<mail host>/send/emails   send one message
//
// The request and the answer have the shape of Resend's API, so its
// libraries work with the mail host as their base URL
// (https://<mail host>/send). Only what OwnMail can do is accepted:
// fields it does not know are refused, never ignored.
//
// Security rules:
//
//   - Sign-in is a sending key as bearer token: an app password with
//     config.AppPassword.SendOnly, checked by signin.Checker.CheckSendingKey
//     (throttle per network, events, the same timing as every other
//     sign-in). App passwords that read mail and the main password are
//     refused, so nothing here can read a mailbox.
//   - Messages go through client.Send and so the submission pipeline like
//     a mail program's: the addresses the mailbox may send as, sending
//     limits and the block of a mailbox that behaves as if its password was
//     stolen, distribution groups, DKIM. The server builds the message:
//     callers never hand in header fields. No copy is kept in Sent.
//   - Requests are limited per key and per mailbox (limits.go); over the
//     limit answers 429 with Retry-After.
//   - Attachments come as data only; a URL to fetch them from is refused
//     (the server never fetches what a request names).
package sendapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/client"
	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/msgtext"
	"github.com/ownlabs-dev/ownmail/internal/mail/signin"
	"github.com/ownlabs-dev/ownmail/internal/mail/submission"
	"github.com/ownlabs-dev/ownmail/internal/mail/web"
)

// Prefix is where the endpoint is mounted on the web socket; programs use
// https://<mail host>/send as their base URL.
const Prefix = web.SendPrefix

// MaxRequestBytes bounds one request: the attachments as base64
// (client.MaxSendAttachmentBytes) and the text. The web socket has the
// same limit for Prefix.
const MaxRequestBytes = web.MaxSendBodyBytes

// Backend is what the endpoint needs of the mail service (*server.Server).
type Backend interface {
	client.Backend
	client.SendBackend
	SignIn() *signin.Checker
}

// Options configure the handler.
type Options struct {
	Backend Backend
	Logger  *slog.Logger
	// Now is the clock of the limits (tests); nil means time.Now.
	Now func() time.Time
	// Client options for every request (tests).
	Client client.Options
}

// Handler serves the endpoint below Prefix.
func Handler(o Options) http.Handler {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	h := &handler{o: o, lim: newLimiter(o.Now)}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /send/emails", h.send)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "There is nothing here: send messages with POST /send/emails.")
	})
	// Programs call this from servers, never from web pages: requests a
	// browser makes for another site are refused.
	return http.NewCrossOriginProtection().Handler(mux)
}

type handler struct {
	o   Options
	lim *limiter
}

// addresses is a list of addresses that may also come as one string, as
// Resend accepts.
type addresses []string

func (a *addresses) UnmarshalJSON(b []byte) error {
	var one string
	if err := json.Unmarshal(b, &one); err == nil {
		*a = nil
		if one != "" {
			*a = []string{one}
		}
		return nil
	}
	var list []string
	if err := json.Unmarshal(b, &list); err != nil {
		return errors.New("give an address or a list of addresses")
	}
	*a = list
	return nil
}

type attachment struct {
	Filename    string `json:"filename"`
	Content     string `json:"content"`
	ContentType string `json:"content_type"`
	// Path is Resend's URL to fetch the file from: refused.
	Path string `json:"path"`
}

type request struct {
	From        string       `json:"from"`
	To          addresses    `json:"to"`
	Cc          addresses    `json:"cc"`
	Bcc         addresses    `json:"bcc"`
	ReplyTo     addresses    `json:"reply_to"`
	Subject     string       `json:"subject"`
	Text        string       `json:"text"`
	HTML        string       `json:"html"`
	Attachments []attachment `json:"attachments"`
	// Fields of Resend that OwnMail does not offer: named, so the answer
	// can say so instead of "unknown field".
	Headers     json.RawMessage `json:"headers"`
	Tags        json.RawMessage `json:"tags"`
	ScheduledAt json.RawMessage `json:"scheduled_at"`
	React       json.RawMessage `json:"react"`
}

func (h *handler) send(w http.ResponseWriter, r *http.Request) {
	dir := h.o.Backend.Directory()
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	token = strings.TrimSpace(token)
	if !strings.EqualFold(scheme, "Bearer") || token == "" {
		unauthorized(w, "Send a sending key as \"Authorization: Bearer op_...\". Make one under App passwords, as \"only for sending\".")
		return
	}
	ip, _ := web.ClientIP(r) // unknown clients share one bucket
	g, err := h.o.Backend.SignIn().CheckSendingKey(dir, ip, token)
	switch {
	case errors.Is(err, signin.ErrThrottled):
		w.Header().Set("Retry-After", strconv.Itoa(int(signin.Window/time.Second)))
		writeError(w, http.StatusTooManyRequests, "rate_limit_exceeded", "Too many failed sign-ins; try again in 15 minutes.")
		return
	case err != nil:
		unauthorized(w, "The sending key is not valid. Only keys made \"only for sending\" work here, not app passwords of mail programs.")
		return
	}
	release, retry, ok := h.lim.acquire(g.StorageID+"/"+g.AppPassword, g.StorageID)
	if !ok {
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(retry.Round(time.Second)/time.Second))))
		writeError(w, http.StatusTooManyRequests, "rate_limit_exceeded", "Too many requests for this mailbox; wait a moment.")
		return
	}
	defer release()

	var in request
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxRequestBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeError(w, http.StatusRequestEntityTooLarge, "validation_error",
				fmt.Sprintf("The request is larger than %d MB.", MaxRequestBytes>>20))
			return
		}
		// The decoder's message names a field, a position or a type, never
		// content.
		writeError(w, http.StatusUnprocessableEntity, "validation_error", "The request is not valid JSON of a message: "+err.Error()+".")
		return
	}
	if _, err := dec.Token(); err != io.EOF {
		writeError(w, http.StatusUnprocessableEntity, "validation_error", "Send one message per request.")
		return
	}
	req, msg := h.compose(dir.Limits().MaxMessageBytes, in)
	if msg != "" {
		writeError(w, http.StatusUnprocessableEntity, "validation_error", msg)
		return
	}
	from := "unknown"
	if ip.IsValid() {
		from = "[" + ip.String() + "]"
	}
	req.Via = submission.Via{From: from, With: "HTTPS (sending key)"}
	if err := h.o.Backend.Store().EnsureMailbox(r.Context(), g.StorageID); err != nil {
		h.o.Logger.Error("send: mailbox", "err", err)
		writeError(w, http.StatusInternalServerError, "application_error", "Something went wrong on the server; nothing was sent.")
		return
	}
	sent, err := client.New(h.o.Backend, g, h.o.Client).Send(r.Context(), req)
	if err != nil {
		h.failed(w, err)
		return
	}
	if sent.Warning != "" {
		h.o.Logger.Warn("send: after sending", "warning", sent.Warning)
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": sent.MessageID})
}

// compose checks the request and turns it into a client.SendRequest; msg
// is what is wrong with it, for the person ("" when nothing is).
func (h *handler) compose(maxMessage int64, in request) (req client.SendRequest, msg string) {
	switch {
	case len(in.Headers) > 0 && string(in.Headers) != "null":
		return req, "Header fields can't be set here: the server writes them."
	case len(in.Tags) > 0 && string(in.Tags) != "null":
		return req, "Tags are not supported."
	case len(in.ScheduledAt) > 0 && string(in.ScheduledAt) != "null":
		return req, "Sending later is not supported: send the message when it should go out."
	case len(in.React) > 0 && string(in.React) != "null":
		return req, "Give the message as text or html."
	case strings.TrimSpace(in.From) == "":
		return req, "Give the sender in from, e.g. \"Shop <shop@example.org>\"."
	case len(in.To) == 0:
		return req, "Give at least one recipient in to."
	case strings.TrimSpace(in.Subject) == "":
		return req, "Give a subject."
	case strings.TrimSpace(in.Text) == "" && strings.TrimSpace(in.HTML) == "":
		return req, "Give the message as text, html or both."
	}
	sender, err := mail.ParseAddress(in.From)
	if err != nil {
		return req, "The sender in from is not a valid address."
	}
	if !config.ValidDisplayName(strings.TrimSpace(sender.Name)) {
		return req, fmt.Sprintf("The sender's name must be one line of at most %d characters, without < > and \".", config.MaxDisplayName)
	}
	text := in.Text
	if strings.TrimSpace(text) == "" {
		// A text version for programs that do not show HTML (and for spam
		// filters, which distrust HTML alone).
		text = msgtext.HTMLText(in.HTML)
	}
	req = client.SendRequest{
		Draft: client.Draft{From: sender.Address, To: in.To, Cc: in.Cc, Bcc: in.Bcc, ReplyTo: in.ReplyTo,
			Subject: in.Subject, Text: text, HTML: in.HTML},
		FromName:   strings.TrimSpace(sender.Name),
		NoSentCopy: true,
	}
	limit := min(int64(client.MaxSendAttachmentBytes), maxMessage)
	var total int64
	for i, a := range in.Attachments {
		n := i + 1
		switch {
		case a.Path != "":
			return req, fmt.Sprintf("Attachment %d: give the file's content as base64 in content; the server does not fetch files from addresses.", n)
		case strings.TrimSpace(a.Filename) == "":
			return req, fmt.Sprintf("Attachment %d: give it a filename.", n)
		case a.Content == "":
			return req, fmt.Sprintf("Attachment %d: give the file's content as base64 in content.", n)
		}
		data, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(strings.Join(strings.Fields(a.Content), ""), "="))
		if err != nil {
			return req, fmt.Sprintf("Attachment %d: content is not valid base64.", n)
		}
		total += int64(len(data))
		if total > limit {
			return req, fmt.Sprintf("The attachments are larger than %d MB together.", limit>>20)
		}
		req.Attachments = append(req.Attachments, client.OutAttachment{Filename: a.Filename, ContentType: a.ContentType, Data: data})
	}
	return req, ""
}

// failed answers an error of client.Send. Refusals of the pipeline and
// mistakes in the message are told as they are; anything else is logged.
func (h *handler) failed(w http.ResponseWriter, err error) {
	var ie *client.InvalidError
	var se *client.SendError
	switch {
	case errors.As(err, &ie):
		writeError(w, http.StatusUnprocessableEntity, "validation_error", sentence(ie.Msg))
	case errors.As(err, &se) && se.Temporary:
		writeError(w, http.StatusTooManyRequests, "rate_limit_exceeded", sentence(se.Msg)+" Nothing was sent; try again later.")
	case errors.As(err, &se):
		writeError(w, http.StatusForbidden, "sending_refused", sentence(se.Msg)+" Nothing was sent.")
	case errors.Is(err, client.ErrNotFound):
		// The sender is the address of a mailbox this one may not send as.
		writeError(w, http.StatusForbidden, "sending_refused", "This mailbox may not send as that address. Nothing was sent.")
	case errors.Is(err, client.ErrDiskFull), errors.Is(err, client.ErrTooLarge), errors.Is(err, client.ErrOverQuota):
		writeError(w, http.StatusUnprocessableEntity, "validation_error", sentence(err.Error())+" Nothing was sent.")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusServiceUnavailable, "application_error", "The request was cancelled; it may or may not have been sent.")
	default:
		h.o.Logger.Error("send: failed", "err", err)
		writeError(w, http.StatusInternalServerError, "application_error", "Something went wrong on the server; nothing was sent.")
	}
}

// sentence starts s with a capital letter and ends it with a full stop.
func sentence(s string) string {
	if s == "" {
		return s
	}
	s = strings.ToUpper(s[:1]) + s[1:]
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}

func unauthorized(w http.ResponseWriter, msg string) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="send"`)
	writeError(w, http.StatusUnauthorized, "invalid_api_key", msg)
}

// writeError answers in Resend's form, which its libraries read.
func writeError(w http.ResponseWriter, status int, name, msg string) {
	writeJSON(w, status, struct {
		StatusCode int    `json:"statusCode"`
		Name       string `json:"name"`
		Message    string `json:"message"`
	}{status, name, msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	var b bytes.Buffer
	_ = json.NewEncoder(&b).Encode(v)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(b.Bytes())
}
