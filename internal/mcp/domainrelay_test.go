package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/control"
)

// A domain's own relay (#179) shows as host:port, without user name or
// password; without one the field is left out.
func TestMailDomainInfoRelay(t *testing.T) {
	v := mailDomainInfoOf(control.MailDomain{Domain: "example.com",
		Relay: &control.MailRelay{Host: "smtp.provider.example", Port: 587, Username: "me", PasswordSet: true}})
	if v.Relay != "smtp.provider.example:587" {
		t.Fatalf("relay %q", v.Relay)
	}
	b, _ := json.Marshal(mailDomainInfoOf(control.MailDomain{Domain: "example.com"}))
	if strings.Contains(string(b), `"relay"`) {
		t.Fatalf("relay without one: %s", b)
	}
}
