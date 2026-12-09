package queue

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"strings"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/lang"
	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// Failure is a recipient a message could not be delivered to.
type Failure struct {
	Recipient string
	// Status is the enhanced status code, e.g. "5.1.1".
	Status string
	// Diagnostic is the reply of the receiving server or what went wrong.
	Diagnostic string
}

// maxOriginalHeader bounds the copy of the original header in a bounce.
const maxOriginalHeader = 64 << 10

func (q *Queue) bounce(ctx context.Context, m storage.QueuedMessage, failed []Failure) {
	var header []byte
	if f, err := q.opts.Store.OpenQueued(m); err == nil {
		header = readHeader(f)
		f.Close()
	}
	q.sendBounce(withQueueID(ctx, m.ID), m.Sender, m.StorageID, header, m.Created, failed)
}

// Bounce delivers a delivery status notification about failed recipients
// into the INBOX of the sender's local mailbox and records an event.
// Without a local mailbox, the notification is queued to the address
// Options.ReturnTo gives for the sender (forwarded mail). Nothing is sent
// for the null sender.
// originalHeader is the header of the failed message (may be nil). The
// message is taken to have arrived now (the over-quota bounce at
// submission); bounces of queued messages give their arrival time.
func (q *Queue) Bounce(ctx context.Context, sender, storageID string, originalHeader []byte, failed []Failure) {
	q.sendBounce(ctx, sender, storageID, originalHeader, q.now(), failed)
}

// sendBounce is Bounce for a message that arrived at arrived (the
// Arrival-Date of the notification).
func (q *Queue) sendBounce(ctx context.Context, sender, storageID string, originalHeader []byte, arrived time.Time, failed []Failure) {
	if len(failed) == 0 {
		return
	}
	var rcpts []string
	for _, f := range failed {
		rcpts = append(rcpts, f.Recipient)
	}
	detail := truncate(fmt.Sprintf("a message to %s could not be delivered: %s",
		strings.Join(rcpts, ", "), failed[0].Diagnostic), 500)
	if q.opts.Event != nil {
		q.opts.Event(config.Event{Kind: config.EventBounced, StorageID: storageID, Address: sender, Detail: detail})
	}
	q.opts.Store.CountTraffic(storage.TrafficBounced, len(failed))
	q.log.Info("mail queue: bounced", queueIDAttr(ctx), "domains", failureDomains(failed), "recipients", len(failed), "status", failed[0].Status)
	if sender == "" {
		return // no bounce for bounces
	}
	dir := q.opts.Directory()
	if storageID == "" {
		// Forwarded mail: the bounce goes back to the original sender,
		// from the null sender (so it is never bounced itself).
		if q.opts.ReturnTo == nil {
			return
		}
		orig, ok := q.opts.ReturnTo(sender)
		if !ok {
			return
		}
		// The original sender is elsewhere: no language is known for them.
		msg := BuildDSN(lang.English, dir.Hostname(), orig, q.now(), arrived, originalHeader, failed)
		if err := q.Enqueue(ctx, bytes.NewReader(msg), "", "", []string{orig}); err != nil {
			q.log.Error("mail queue: enqueue bounce", "err", err)
		}
		return
	}
	if _, ok := dir.MailboxByStorageID(storageID); !ok {
		q.log.Warn("mail queue: bounce dropped, mailbox no longer exists", "storage_id", storageID)
		return
	}
	language, err := q.opts.Store.Language(ctx, storageID)
	if err != nil {
		q.log.Warn("mail queue: language of a mailbox", "storage_id", storageID, "err", err)
	}
	msg := BuildDSN(lang.Of(language), dir.Hostname(), sender, q.now(), arrived, originalHeader, failed)
	_, err = q.opts.Store.Append(ctx, storageID, storage.Inbox, bytes.NewReader(msg), storage.AppendOptions{})
	if err != nil {
		q.log.Error("mail queue: store bounce", "storage_id", storageID, "err", err)
	}
}

// readHeader reads the header of a message (up to the empty line).
func readHeader(r io.Reader) []byte {
	br := bufio.NewReader(io.LimitReader(r, maxOriginalHeader))
	var out bytes.Buffer
	for {
		line, err := br.ReadBytes('\n')
		if len(bytes.TrimRight(line, "\r\n")) == 0 {
			break
		}
		out.Write(line)
		if err != nil {
			break
		}
	}
	return out.Bytes()
}

// dsnTexts are the words of a bounce people read, in the language of the
// sender's mailbox (English for a sender elsewhere). The machine-readable
// part stays as RFC 3464 has it.
var dsnTexts = lang.Catalog{
	"from":    {lang.English: "Mail Delivery System", lang.German: "Mail-Zustelldienst"},
	"subject": {lang.English: "Undelivered Mail Returned to Sender", lang.German: "Nicht zustellbare Mail"},
	"intro":   {lang.English: "This is the mail system at {host}.", lang.German: "Hier ist das Mailsystem von {host}."},
	"failed": {
		lang.English: "Your message could not be delivered to the following recipients:",
		lang.German:  "Deine Nachricht konnte an folgende Empfänger nicht zugestellt werden:",
	},
}

// BuildDSN builds a delivery status notification (RFC 3464, a
// multipart/report) from MAILER-DAEMON@hostname to sender, with a
// Return-Path of the null sender, ready to be stored; its words are in t.
// now is its Date, arrived the time the failed message reached this
// server (its Arrival-Date, RFC 3464 §2.2.5).
func BuildDSN(t lang.Tag, hostname, sender string, now, arrived time.Time, originalHeader []byte, failed []Failure) []byte {
	rnd := make([]byte, 12)
	rand.Read(rnd)
	boundary := "dsn-" + hex.EncodeToString(rnd)
	var b bytes.Buffer
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	w("Return-Path: <>\r\n")
	w("From: %s <MAILER-DAEMON@%s>\r\n", mime.QEncoding.Encode("utf-8", dsnTexts.Text(t, "from")), hostname)
	w("To: <%s>\r\n", sender)
	w("Subject: %s\r\n", mime.QEncoding.Encode("utf-8", dsnTexts.Text(t, "subject")))
	w("Date: %s\r\n", now.Format(time.RFC1123Z))
	w("Message-ID: <%s.dsn@%s>\r\n", hex.EncodeToString(rnd), hostname)
	w("Auto-Submitted: auto-replied\r\n")
	w("MIME-Version: 1.0\r\n")
	w("Content-Type: multipart/report; report-type=delivery-status;\r\n\tboundary=\"%s\"\r\n", boundary)
	w("\r\n")
	w("This is a MIME-encapsulated message.\r\n\r\n")

	w("--%s\r\n", boundary)
	w("Content-Type: text/plain; charset=utf-8\r\n")
	w("Content-Transfer-Encoding: 8bit\r\n\r\n")
	w("%s\r\n\r\n", dsnTexts.Text(t, "intro", "host", hostname))
	w("%s\r\n\r\n", dsnTexts.Text(t, "failed"))
	for _, f := range failed {
		w("  <%s>: %s\r\n", f.Recipient, oneLine(f.Diagnostic))
	}
	w("\r\n")

	// Internationalized recipients (RFC 6533): their addresses are of
	// type utf-8 in a message/global-delivery-status, which may hold UTF-8.
	statusType := "message/delivery-status"
	for _, f := range failed {
		if !config.IsASCII(f.Recipient) {
			statusType = "message/global-delivery-status"
		}
	}
	w("--%s\r\n", boundary)
	w("Content-Type: %s\r\n\r\n", statusType)
	w("Reporting-MTA: dns; %s\r\n", hostname)
	w("Arrival-Date: %s\r\n", arrived.Format(time.RFC1123Z))
	for _, f := range failed {
		w("\r\n")
		if config.IsASCII(f.Recipient) {
			w("Final-Recipient: rfc822; %s\r\n", f.Recipient)
		} else {
			w("Final-Recipient: utf-8; %s\r\n", utf8AddrUnitext(f.Recipient))
		}
		w("Action: failed\r\n")
		status := f.Status
		if status == "" {
			status = "5.0.0"
		}
		w("Status: %s\r\n", status)
		w("Diagnostic-Code: smtp; %s\r\n", oneLine(f.Diagnostic))
	}
	w("\r\n")

	if len(originalHeader) > 0 {
		w("--%s\r\n", boundary)
		// A header with UTF-8 (RFC 6532) is a message/global-headers
		// part (RFC 6533 6.4).
		if config.IsASCII(string(originalHeader)) {
			w("Content-Type: text/rfc822-headers\r\n\r\n")
		} else {
			w("Content-Type: message/global-headers\r\n\r\n")
		}
		b.Write(bytes.TrimRight(originalHeader, "\r\n"))
		w("\r\n\r\n")
	}
	w("--%s--\r\n", boundary)
	return b.Bytes()
}

// utf8AddrUnitext encodes an address for a utf-8 address type in a
// message/global-delivery-status (RFC 6533 3, utf-8-addr-unitext): UTF-8
// as it is, and of ASCII only printable characters other than a
// backslash, "+" and "=", the rest as \x{HEX}.
func utf8AddrUnitext(addr string) string {
	var b strings.Builder
	for _, r := range addr {
		if r < 0x80 && (r <= 0x20 || r >= 0x7f || r == '\\' || r == '+' || r == '=') || r >= 0x80 && r < 0xa0 {
			fmt.Fprintf(&b, "\\x{%X}", r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
