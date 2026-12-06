package dav

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/mail/signin"
	"github.com/ownlabs-dev/ownmail/internal/mail/web"
)

// The calendar in the browser signs in with the mailbox area's session;
// without one, a browser is not asked for a password.
func TestSessionSignIn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m, _ := e.srv.Directory().Mailbox(alice)
	h := New(Options{Backend: e.srv, Logger: e.log, SessionCookie: "s", Authenticate: func(r *http.Request) (signin.Grant, bool) {
		if c, err := r.Cookie("s"); err == nil && c.Value == "good" {
			return signin.Grant{Mailbox: *m}, true
		}
		return signin.Grant{}, false
	}})
	ts := httptest.NewServer(web.Handler(web.Options{DAV: h}))
	defer ts.Close()
	put := func(cookie string) *http.Response {
		req, _ := http.NewRequest("PUT", ts.URL+"/dav/calendars/"+alice+"/calendar/web.ics", strings.NewReader(
			"BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\nBEGIN:VEVENT\r\nUID:web\r\nDTSTAMP:20260101T000000Z\r\nDTSTART:20260303T100000Z\r\nDTEND:20260303T110000Z\r\nSUMMARY:From the browser\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"))
		req.Host = host
		req.Header.Set("Content-Type", "text/calendar")
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "s", Value: cookie})
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res
	}
	if res := put("good"); res.StatusCode != http.StatusCreated {
		t.Fatalf("with session %d", res.StatusCode)
	}
	if res := put("bad"); res.StatusCode != 401 || res.Header.Get("WWW-Authenticate") != "" {
		t.Fatalf("ended session %d %q", res.StatusCode, res.Header.Get("WWW-Authenticate"))
	}
	if res := put(""); res.StatusCode != 401 || res.Header.Get("WWW-Authenticate") == "" {
		t.Fatalf("no session %d", res.StatusCode)
	}
}
