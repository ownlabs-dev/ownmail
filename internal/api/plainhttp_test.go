package api

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

// TestPlainHTTPSignIn: where the browser would drop the secure cookie, the
// session answer lets the sign-in screen say so and the log names the way
// out; behind HTTPS, on localhost and with -insecure-http nothing is said.
func TestPlainHTTPSignIn(t *testing.T) {
	// Not parallel: it overwrites the default logger.
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	e := newEnv(t, nil)
	e.setUp()
	for _, c := range []struct {
		name, host, origin string
		insecure           bool
		secureCookie, warn bool
	}{
		{"address in the network", "192.0.2.10:8080", "http://192.0.2.10:8080", false, true, true},
		{"insecure-http", "192.0.2.10:8080", "http://192.0.2.10:8080", true, false, false},
		{"localhost", "localhost:8080", "http://localhost:8080", false, false, false},
		{"HTTPS at a proxy that is not trusted", "mail.example.com", "https://mail.example.com", false, true, false},
		{"a program without Origin", "mail.example.com", "", false, true, false},
	} {
		e.srv.InsecureHTTP = c.insecure
		state := decode[struct {
			SecureCookie bool `json:"secure_cookie"`
		}](t, e.do(req{method: "GET", path: "/api/session", host: c.host}))
		if state.SecureCookie != c.secureCookie {
			t.Errorf("%s: secure_cookie %v", c.name, state.SecureCookie)
		}
		headers := map[string]string{}
		if c.origin != "" {
			headers["Origin"] = c.origin
		}
		signIn := func(password string, status int) string {
			logs.Reset()
			rec := e.do(req{method: "POST", path: "/api/session", host: c.host, headers: headers, body: jsonOf("email", e.email, "password", password)})
			wantStatus(t, rec, status, "")
			return logs.String()
		}
		if got := signIn(e.password, 200); strings.Contains(got, "OWNMAIL_INSECURE_HTTP") != c.warn {
			t.Errorf("%s: log %q", c.name, got)
		}
		if got := signIn("wrong "+e.password, 401); strings.Contains(got, "OWNMAIL_INSECURE_HTTP") {
			t.Errorf("%s: logged for a wrong password: %q", c.name, got)
		}
	}
}
