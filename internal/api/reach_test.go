package api

import (
	"encoding/json"
	"strings"
	"testing"
)

// The check from outside: the routes pass the rules of internal/control
// on (only a signed-in admin starts it; access tokens read).
func TestReachRoutes(t *testing.T) {
	t.Parallel()
	e := newEnv(t, &fakeMailService{})
	e.setUp()
	rec := e.as("GET", "/api/mail/reach", "")
	wantStatus(t, rec, 200, "")
	wantKeys(t, rec.Body.Bytes(), "available", "configured", "running", "result")
	// No checking service is set: nothing to start.
	rec = e.as("POST", "/api/mail/reach", "")
	wantStatus(t, rec, 409, "No checking service is set")

	rec = e.do(req{method: "POST", path: "/api/tokens", body: jsonOf("name", "assistant"), cookie: e.cookie, csrf: true})
	var tok struct{ Token string }
	json.Unmarshal(rec.Body.Bytes(), &tok)
	if tok.Token == "" {
		t.Fatalf("token: %s", rec.Body.String())
	}
	bearer := map[string]string{"Authorization": "Bearer " + tok.Token}
	if rec := e.do(req{method: "GET", path: "/api/mail/reach", headers: bearer}); rec.Code != 200 {
		t.Errorf("reading with a token: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "POST", path: "/api/mail/reach", headers: bearer}); rec.Code != 403 || !strings.Contains(rec.Body.String(), "signed in with a password") {
		t.Errorf("starting with a token: %d %s", rec.Code, rec.Body.String())
	}
}
