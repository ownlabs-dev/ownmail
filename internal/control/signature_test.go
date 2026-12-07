package control

import (
	"context"
	"testing"
)

// The signature switch of a domain: off by default; a domain admin turns
// it on for their domain only, it is pushed and recorded once; others
// don't see the domain, and a read-only token may not change it.
func TestMailDomainAddSignature(t *testing.T) {
	ctx := context.Background()
	w := newMailWorld(t)
	bob := domainAdmin(t, w.svc, "keeper@example.org", "bobsite.example.com")
	pushed := func(name string) bool {
		t.Helper()
		for _, d := range w.mail.last().Domains {
			if d.Name == name {
				return d.AddSignature
			}
		}
		t.Fatalf("domain %s not pushed", name)
		return false
	}
	if d, err := w.svc.MailDomainOf(ctx, bob, "bobsite.example.com"); err != nil || d.AddSignature {
		t.Fatalf("default: %+v %v", d, err)
	}
	d, err := w.svc.SetMailDomainAddSignature(ctx, bob, "BobSite.example.com", true)
	if err != nil || !d.AddSignature || d.Domain != "bobsite.example.com" {
		t.Fatalf("on: %+v %v", d, err)
	}
	if !pushed("bobsite.example.com") || pushed("rootsite.example.com") {
		t.Fatal("not pushed, or pushed for the wrong domain")
	}
	if _, err := w.svc.SetMailDomainAddSignature(ctx, bob, "bobsite.example.com", true); err != nil {
		t.Fatal(err)
	}
	if a := w.activity(t, "mail.domain.signature"); len(a) != 1 || a[0].Target != "bobsite.example.com" || a[0].Detail != "on" {
		t.Fatalf("activity: %+v", a)
	}
	if _, err := w.svc.SetMailDomainAddSignature(ctx, bob, "rootsite.example.com", true); KindOf(err) != NotFound {
		t.Fatalf("other's domain: %v", err)
	}
	if _, err := w.svc.SetMailDomainAddSignature(ctx, nobody, "bobsite.example.com", false); KindOf(err) != Unauthenticated {
		t.Fatalf("nobody: %v", err)
	}
	if d, err := w.svc.SetMailDomainAddSignature(ctx, bob, "bobsite.example.com", false); err != nil || d.AddSignature || pushed("bobsite.example.com") {
		t.Fatalf("off: %+v %v", d, err)
	}
}
