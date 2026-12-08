package control

import (
	"context"
	"crypto/rand"
	"strings"
	"testing"
	"time"

	"github.com/ownlabs-dev/panzerschrank"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

func TestTokens(t *testing.T) {
	ctx := context.Background()
	svc, now := authService(t)
	key := make([]byte, panzerschrank.KeySize)
	rand.Read(key)
	box, err := panzerschrank.New(key)
	if err != nil {
		t.Fatal(err)
	}
	svc.secrets = box
	_, _, secret := setUp(t, svc)
	root, err := svc.SessionActor(ctx, secret)
	if err != nil {
		t.Fatal(err)
	}

	// Validation.
	for _, c := range []struct {
		name, access string
		days         int
	}{{"", "write", 0}, {strings.Repeat("x", 65), "write", 0}, {"n", "admin", 0}, {"n", "read", -1}, {"n", "read", MaxTokenDays + 1}} {
		_, err := svc.CreateToken(ctx, root, c.name, c.access, c.days)
		wantKind(t, err, Invalid)
	}

	w, err := svc.CreateToken(ctx, root, " Assistant ", "", 30)
	if err != nil || w.Name != "Assistant" || w.Access != "write" || !strings.HasPrefix(w.Secret, TokenPrefix) || w.ExpiresAt == nil {
		t.Fatalf("create: %+v %v", w, err)
	}
	r, err := svc.CreateToken(ctx, root, "Reader", "read", 0)
	if err != nil || r.ExpiresAt != nil {
		t.Fatalf("create read: %+v %v", r, err)
	}

	// A token acts as its admin, the read token only reads.
	wa, err := svc.TokenActor(ctx, w.Secret)
	if err != nil || wa.Via != ViaToken || wa.UserID != root.UserID || wa.ReadOnly || wa.label() != "root@example.org via token Assistant" {
		t.Fatalf("write actor: %+v %v", wa, err)
	}
	ra, err := svc.TokenActor(ctx, r.Secret)
	if err != nil || !ra.ReadOnly {
		t.Fatalf("read actor: %+v %v", ra, err)
	}
	if _, err := svc.EnableMailDomain(ctx, wa, "example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.MailDomains(ctx, ra); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Settings(ctx, ra); err != nil {
		t.Fatal(err)
	}
	_, err = svc.EnableMailDomain(ctx, ra, "example.net")
	wantKind(t, err, Forbidden)
	_, err = svc.UpdateSettings(ctx, ra, SettingsUpdate{})
	wantKind(t, err, Forbidden)
	if _, err := svc.UpdateSettings(ctx, wa, SettingsUpdate{}); err != nil {
		t.Fatal(err)
	}

	// Tokens never manage tokens, admins or the password.
	_, err = svc.CreateToken(ctx, wa, "more", "write", 0)
	wantKind(t, err, Forbidden)
	_, err = svc.Tokens(ctx, wa)
	wantKind(t, err, Forbidden)
	_, err = svc.CreateAdmin(ctx, wa, "x@example.org", newPassword(), all)
	wantKind(t, err, Forbidden)

	// The list never holds a secret and records the use.
	list, err := svc.Tokens(ctx, root)
	if err != nil || len(list) != 2 || list[0].LastUsedAt == nil {
		t.Fatalf("list: %+v %v", list, err)
	}

	// Wrong or unknown tokens.
	for _, bad := range []string{"", "op_x", TokenPrefix + "unknown", w.Secret + "x"} {
		_, err := svc.TokenActor(ctx, bad)
		wantKind(t, err, Unauthenticated)
	}

	// Expiry.
	*now = now.Add(31 * 24 * time.Hour)
	_, err = svc.TokenActor(ctx, w.Secret)
	wantKind(t, err, Unauthenticated)
	if list, _ := svc.Tokens(ctx, root); !list[0].Expired || list[1].Expired {
		t.Fatalf("expired: %+v", list)
	}

	// Revoking: it stops at once; another admin's token is not found.
	bobAdmin, err := svc.CreateAdmin(ctx, root, "bob@example.org", newPassword(), all)
	if err != nil {
		t.Fatal(err)
	}
	other := Actor{UserID: bobAdmin.ID, Name: bobAdmin.Email, Admin: true, Via: ViaSession}
	wantKind(t, svc.DeleteToken(ctx, other, r.ID), NotFound)
	if err := svc.DeleteToken(ctx, root, r.ID); err != nil {
		t.Fatal(err)
	}
	_, err = svc.TokenActor(ctx, r.Secret)
	wantKind(t, err, Unauthenticated)
	wantKind(t, svc.DeleteToken(ctx, root, r.ID), NotFound)

	// Removing the admin ends their tokens.
	bt, err := svc.CreateToken(ctx, other, "bob's", "write", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteAdmin(ctx, root, bobAdmin.ID); err != nil {
		t.Fatal(err)
	}
	_, err = svc.TokenActor(ctx, bt.Secret)
	wantKind(t, err, Unauthenticated)
}

// TestTokenNeverGetsPasswordsOrMail: what no access token may do, whatever
// its access, and that a read-only token's check of a domain only reads.
func TestTokenNeverGetsPasswordsOrMail(t *testing.T) {
	ctx := context.Background()
	w := newMailWorld(t)
	svc := w.svc
	tok := Actor{UserID: admin.UserID, Name: admin.Name, Admin: true, Via: ViaToken, tokenName: "writer"}
	ro := tok
	ro.ReadOnly = true

	shared, err := svc.CreateMailbox(ctx, admin, "rootsite.example.com", MailboxInput{LocalPart: "team", Kind: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	pw := newPassword()
	only := true
	for name, err := range map[string]error{
		"password":           svc.SetMailboxPassword(ctx, tok, w.rootBox, pw),
		"app password":       second(svc.CreateAppPassword(ctx, tok, w.rootBox, "phone", false)),
		"app passwords only": second(svc.SetMailboxAccount(ctx, tok, w.rootBox, MailboxAccount{AppPasswordsOnly: &only})),
		"kind with password": second(svc.SetMailboxKind(ctx, tok, shared.ID, "personal", pw)),
		"create with password": second(svc.CreateMailbox(ctx, tok, "rootsite.example.com",
			MailboxInput{LocalPart: "max", Password: pw})),
		"export":       second(svc.ExportMailbox(ctx, tok, w.rootBox)),
		"import check": second(svc.CheckMailImport(ctx, tok, w.rootBox, config.ImportSource{})),
		"import start": second(svc.StartMailImport(ctx, tok, w.rootBox, config.ImportStart{})),
		"upload":       second(svc.CreateMailUpload(ctx, tok, w.rootBox, config.UploadRequest{})),
		"upload part":  second(svc.UploadMailPart(ctx, tok, w.rootBox, "job", 0, strings.NewReader("x"), 1)),
		"resume":       second(svc.ResumeMailImport(ctx, tok, w.rootBox, "job", config.ImportResume{})),
	} {
		if KindOf(err) != Forbidden || !strings.Contains(err.Error(), "access token") {
			t.Errorf("%s: %v", name, err)
		}
	}

	// A token makes a personal mailbox only with a password nobody knows.
	m, err := svc.CreateMailboxWithRandomPassword(ctx, tok, "rootsite.example.com", MailboxInput{LocalPart: "max"})
	if err != nil || m.Kind != "personal" {
		t.Fatalf("random password: %+v %v", m, err)
	}
	_, err = svc.CreateMailboxWithRandomPassword(ctx, tok, "rootsite.example.com", MailboxInput{LocalPart: "eve", Password: pw})
	wantKind(t, err, Invalid)
	// Everything else of a mailbox works with the token.
	if _, err := svc.SetMailboxAccount(ctx, tok, w.rootBox, MailboxAccount{DisplayName: strp("Root")}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetMailboxKind(ctx, tok, m.ID, "shared", ""); err != nil && KindOf(err) != NotSynced {
		t.Fatal(err)
	}

	// A read-only token's check reads: the domain stays inactive although
	// its MX record points here now.
	if _, err := svc.EnableMailDomain(ctx, admin, "new.example.com"); err != nil {
		t.Fatal(err)
	}
	w.mx.point("new.example.com", testMailHost)
	w.now = w.now.Add(time.Hour)
	if d, err := svc.CheckMailDomain(ctx, ro, "new.example.com"); err != nil || d.Active {
		t.Fatalf("read-only check: %+v %v", d, err)
	}
	if d, err := svc.CheckMailDomain(ctx, tok, "new.example.com"); err != nil || !d.Active {
		t.Fatalf("write check: %+v %v", d, err)
	}

	// Token names follow the rules of names elsewhere.
	_, _, secret := setUp(t, svc)
	root, err := svc.SessionActor(ctx, secret)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"line\nbreak", "tab\there", `quote"d`, "<x>"} {
		_, err := svc.CreateToken(ctx, root, bad, "read", 0)
		wantKind(t, err, Invalid)
	}
}

func second[T any](_ T, err error) error { return err }
