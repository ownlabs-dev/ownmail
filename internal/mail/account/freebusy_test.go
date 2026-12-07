package account

import (
	"context"
	"strings"
	"testing"
)

// TestFreeBusySwitch: showing others when one is busy is on by default and
// is user data of the mail service, changed without the panel.
func TestFreeBusySwitch(t *testing.T) {
	e := newEnv(t)
	cookie := e.signIn(address, password)
	want(t, e.do(req{method: "GET", path: "/account/api/me", cookie: cookie}), 200, `"free_busy_shown":true`)
	rec := e.do(req{method: "PUT", path: "/account/api/free-busy", cookie: cookie, body: `{"shown":false}`})
	want(t, rec, 200, `"free_busy_shown":false`)
	hidden, err := e.srv.Store().FreeBusyHidden(context.Background(), e.mailbox().StorageID)
	if err != nil || !hidden {
		t.Fatalf("hidden %v %v", hidden, err)
	}
	want(t, e.do(req{method: "PUT", path: "/account/api/free-busy", cookie: cookie, body: `{}`}), 400, "")
	want(t, e.do(req{method: "PUT", path: "/account/api/free-busy", cookie: cookie, body: `{"shown":true}`}), 200, `"free_busy_shown":true`)
}

// TestInvitationMailSwitch: the mail about invitations is on by default,
// each person turns it off for themselves, and the other settings stay.
func TestInvitationMailSwitch(t *testing.T) {
	e := newEnv(t)
	cookie := e.signIn(address, password)
	want(t, e.do(req{method: "GET", path: "/account/api/me", cookie: cookie}), 200, `"notify_invitations":true`)
	want(t, e.do(req{method: "PUT", path: "/account/api/free-busy", cookie: cookie, body: `{"shown":false}`}), 200, "")
	rec := e.do(req{method: "PUT", path: "/account/api/invitation-mail", cookie: cookie, body: `{"on":false}`})
	want(t, rec, 200, `"notify_invitations":false`)
	want(t, rec, 200, `"free_busy_shown":false`)
	on, err := e.srv.Store().InvitationMail(context.Background(), e.mailbox().StorageID)
	if err != nil || on {
		t.Fatalf("on %v %v", on, err)
	}
	want(t, e.do(req{method: "PUT", path: "/account/api/invitation-mail", cookie: cookie, body: `{}`}), 400, "")
	want(t, e.do(req{method: "PUT", path: "/account/api/invitation-mail", cookie: cookie, body: `{"on":true}`}), 200, `"notify_invitations":true`)
}

// TestLanguageSwitch: the person's language for the mails the mail service
// writes is none at first, then the one chosen in the mailbox area.
func TestLanguageSwitch(t *testing.T) {
	e := newEnv(t)
	cookie := e.signIn(address, password)
	want(t, e.do(req{method: "GET", path: "/account/api/me", cookie: cookie}), 200, `"language":""`)
	want(t, e.do(req{method: "PUT", path: "/account/api/language", cookie: cookie, body: `{"language":"fr"}`}), 400, "language_unknown")
	want(t, e.do(req{method: "PUT", path: "/account/api/language", cookie: cookie, body: `{"language":"de"}`}), 200, `"language":"de"`)
	got, err := e.srv.Store().Language(context.Background(), e.mailbox().StorageID)
	if err != nil || got != "de" {
		t.Fatalf("language %q %v", got, err)
	}
}

// TestSignature: the person's signature is none at first, then the one
// set in the mailbox area, without trailing blank lines; a long one is
// refused.
func TestSignature(t *testing.T) {
	e := newEnv(t)
	cookie := e.signIn(address, password)
	want(t, e.do(req{method: "GET", path: "/account/api/me", cookie: cookie}), 200, `"signature":""`)
	want(t, e.do(req{method: "PUT", path: "/account/api/signature", cookie: cookie, body: `{}`}), 400, "say_signature")
	want(t, e.do(req{method: "PUT", path: "/account/api/signature", cookie: cookie, body: `{"signature":"` + strings.Repeat("x", 4001) + `"}`}), 400, "signature_long")
	want(t, e.do(req{method: "PUT", path: "/account/api/signature", cookie: cookie, body: `{"signature":"Anna Beispiel\r\nBeispiel GmbH\n\n"}`}), 200, `"signature":"Anna Beispiel\nBeispiel GmbH"`)
	got, err := e.srv.Store().Signature(context.Background(), e.mailbox().StorageID)
	if err != nil || got != "Anna Beispiel\nBeispiel GmbH" {
		t.Fatalf("signature %q %v", got, err)
	}
}
