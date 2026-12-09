package control

import (
	"context"
	"testing"
)

// Tagged addresses of a domain (#178): on by default; a domain admin turns
// them off for their domain only, it is pushed and recorded once; others
// don't see the domain, and nobody signed in may not change it.
func TestMailDomainPlusAddressing(t *testing.T) {
	ctx := context.Background()
	w := newMailWorld(t)
	bob := domainAdmin(t, w.svc, "keeper@example.org", "bobsite.example.com")
	pushedOff := func(name string) bool {
		t.Helper()
		for _, d := range w.mail.last().Domains {
			if d.Name == name {
				return d.NoPlusAddressing
			}
		}
		t.Fatalf("domain %s not pushed", name)
		return false
	}
	if d, err := w.svc.MailDomainOf(ctx, bob, "bobsite.example.com"); err != nil || !d.PlusAddressing {
		t.Fatalf("default: %+v %v", d, err)
	}
	d, err := w.svc.SetMailDomainPlusAddressing(ctx, bob, "BobSite.example.com", false)
	if err != nil || d.PlusAddressing || d.Domain != "bobsite.example.com" {
		t.Fatalf("off: %+v %v", d, err)
	}
	if !pushedOff("bobsite.example.com") || pushedOff("rootsite.example.com") {
		t.Fatal("not pushed, or pushed for the wrong domain")
	}
	if _, err := w.svc.SetMailDomainPlusAddressing(ctx, bob, "bobsite.example.com", false); err != nil {
		t.Fatal(err)
	}
	if a := w.activity(t, "mail.domain.plus-addressing"); len(a) != 1 || a[0].Target != "bobsite.example.com" || a[0].Detail != "off" {
		t.Fatalf("activity: %+v", a)
	}
	if _, err := w.svc.SetMailDomainPlusAddressing(ctx, bob, "rootsite.example.com", false); KindOf(err) != NotFound {
		t.Fatalf("other's domain: %v", err)
	}
	if _, err := w.svc.SetMailDomainPlusAddressing(ctx, nobody, "bobsite.example.com", true); KindOf(err) != Unauthenticated {
		t.Fatalf("nobody: %v", err)
	}
	if d, err := w.svc.SetMailDomainPlusAddressing(ctx, bob, "bobsite.example.com", true); err != nil || !d.PlusAddressing || pushedOff("bobsite.example.com") {
		t.Fatalf("on: %+v %v", d, err)
	}
}
