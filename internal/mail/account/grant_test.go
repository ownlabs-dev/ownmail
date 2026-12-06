package account

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The mail program in the browser signs in with the area's session, under
// the same rules as the area's own requests.
func TestGrant(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie := e.signIn(address, password)
	r := func(method, host string, header map[string]string, cookie string) *http.Request {
		hr := httptest.NewRequest(method, "/jmap/api", nil)
		hr.Host = host
		for k, v := range header {
			hr.Header.Set(k, v)
		}
		if cookie != "" {
			hr.AddCookie(&http.Cookie{Name: CookieName, Value: cookie})
		}
		return hr
	}
	ok := map[string]string{CSRFHeader: "1", "Origin": "https://" + host, "Sec-Fetch-Site": "same-origin"}
	if g, yes := e.h.Grant(r("POST", host, ok, cookie)); !yes || g.StorageID != idAlice {
		t.Fatalf("session refused: %+v", g)
	}
	if _, yes := e.h.Grant(r("GET", host, nil, cookie)); !yes {
		t.Fatal("reading refused")
	}
	for name, req := range map[string]*http.Request{
		"no cookie":      r("POST", host, ok, ""),
		"made up":        r("POST", host, ok, "x"+cookie[1:]),
		"other name":     r("GET", "other.example", nil, cookie),
		"no csrf header": r("POST", host, map[string]string{"Origin": "https://" + host}, cookie),
		"other site":     r("POST", host, map[string]string{CSRFHeader: "1", "Sec-Fetch-Site": "cross-site"}, cookie),
	} {
		if _, yes := e.h.Grant(req); yes {
			t.Errorf("%s: signed in", name)
		}
	}
	// A password changed by an admin ends it.
	e.cfg.Mailboxes[0].PasswordHash = "$argon2id$v=19$m=8,t=1,p=1$c2FsdHNhbHQ$aGFzaGhhc2hoYXNo"
	if err := e.srv.Load(t.Context(), e.cfg); err != nil {
		t.Fatal(err)
	}
	if _, yes := e.h.Grant(r("GET", host, nil, cookie)); yes {
		t.Fatal("session after password change")
	}
}
