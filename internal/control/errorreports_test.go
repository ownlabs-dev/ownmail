package control

import (
	"context"
	"sync"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/errorreports"
)

// fakeReporter records what it is told.
type fakeReporter struct {
	mu        sync.Mutex
	available bool
	on        bool
	id        string
	calls     int
}

func (f *fakeReporter) Available() bool { return f.available }

func (f *fakeReporter) SetEnabled(on bool, id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.on, f.id, f.calls = on, id, f.calls+1
}

func (f *fakeReporter) Example(id string) errorreports.Report {
	return errorreports.Report{Kind: errorreports.KindError, Installation: id}
}

func (f *fakeReporter) state() (bool, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.on, f.id
}

func reportsService(t *testing.T, rep ErrorReporter, off bool) *Service {
	t.Helper()
	svc := newService(t)
	svc.reporter = rep
	svc.opts.ErrorReportsOff = off
	return svc
}

func TestErrorReportsOnAndOff(t *testing.T) {
	ctx := context.Background()
	rep := &fakeReporter{available: true}
	svc := reportsService(t, rep, false)

	v, err := svc.ErrorReports(ctx, admin)
	if err != nil || !v.Available || v.State != ErrorReportsUndecided || v.Example == nil || v.Example.Installation != "" {
		t.Fatalf("before a choice: %+v %v", v, err)
	}
	v, err = svc.SetErrorReports(ctx, admin, true)
	if err != nil || v.State != ErrorReportsOn {
		t.Fatalf("on: %+v %v", v, err)
	}
	on, id := rep.state()
	if !on || len(id) != 32 || v.Example.Installation != id {
		t.Fatalf("reporter on=%v id=%q example %+v", on, id, v.Example)
	}
	// Turning it on again keeps the id.
	if _, err := svc.SetErrorReports(ctx, admin, true); err != nil {
		t.Fatal(err)
	}
	if _, again := rep.state(); again != id {
		t.Fatalf("id changed to %q", again)
	}

	v, err = svc.SetErrorReports(ctx, admin, false)
	if err != nil || v.State != ErrorReportsOff {
		t.Fatalf("off: %+v %v", v, err)
	}
	if on, id := rep.state(); on || id != "" {
		t.Fatalf("reporter still on=%v id=%q", on, id)
	}
	// Turned on again, the installation gets a new id.
	if _, err := svc.SetErrorReports(ctx, admin, true); err != nil {
		t.Fatal(err)
	}
	if _, next := rep.state(); next == id || next == "" {
		t.Fatalf("no new id: %q", next)
	}
	acts, err := svc.Activities(ctx, admin, 10)
	if err != nil || len(acts) != 3 || acts[0].Action != "settings.error_reports" {
		t.Fatalf("activity %+v %v", acts, err)
	}
}

// The stored choice is applied when the server starts.
func TestErrorReportsAppliedAtStart(t *testing.T) {
	ctx := context.Background()
	rep := &fakeReporter{available: true}
	svc := reportsService(t, rep, false)
	if _, err := svc.SetErrorReports(ctx, admin, true); err != nil {
		t.Fatal(err)
	}
	_, id := rep.state()
	again := &fakeReporter{available: true}
	svc.reporter = again
	svc.loadErrorReports(ctx)
	if on, got := again.state(); !on || got != id {
		t.Fatalf("at start: on=%v id=%q, want %q", on, got, id)
	}
	// -error-reports=false wins over the stored choice.
	svc.opts.ErrorReportsOff = true
	svc.loadErrorReports(ctx)
	if on, _ := again.state(); on {
		t.Fatal("on despite -error-reports=false")
	}
}

func TestErrorReportsWho(t *testing.T) {
	ctx := context.Background()
	svc := reportsService(t, &fakeReporter{available: true}, false)
	readOnly := tokenActor
	readOnly.ReadOnly = true
	oauth := admin
	oauth.Via = ViaOAuth
	for name, c := range map[string]struct {
		a    Actor
		want Kind
	}{
		"nobody":       {nobody, Unauthenticated},
		"access token": {tokenActor, Forbidden},
		"read-only":    {readOnly, Forbidden},
		"program":      {oauth, Forbidden},
		"domain admin": {Actor{UserID: "9", Name: "dom@example.org", Via: ViaSession}, Forbidden},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := svc.SetErrorReports(ctx, c.a, true)
			wantKind(t, err, c.want)
		})
	}
	// An access token may read the state.
	if _, err := svc.ErrorReports(ctx, tokenActor); err != nil {
		t.Fatal(err)
	}
}

func TestErrorReportsUnavailable(t *testing.T) {
	ctx := context.Background()
	for name, svc := range map[string]*Service{
		"no reporter":  reportsService(t, nil, false),
		"no address":   reportsService(t, &fakeReporter{}, false),
		"off for good": reportsService(t, &fakeReporter{available: true}, true),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := svc.SetErrorReports(ctx, admin, true)
			if err == nil {
				t.Fatal("turned on")
			}
			if svc.ErrorReportsOffered() {
				t.Fatal("offered")
			}
			// Off always works.
			if _, err := svc.SetErrorReports(ctx, admin, false); err != nil {
				t.Fatal(err)
			}
		})
	}
	v, _ := reportsService(t, &fakeReporter{available: true}, true).ErrorReports(ctx, admin)
	if !v.Locked || v.State != ErrorReportsOff {
		t.Fatalf("locked: %+v", v)
	}
}

func TestSetupChoosesErrorReports(t *testing.T) {
	ctx := context.Background()
	for _, choice := range []bool{true, false} {
		svc, _ := authService(t)
		rep := &fakeReporter{available: true}
		svc.reporter = rep
		if !svc.ErrorReportsOffered() {
			t.Fatal("not offered")
		}
		_, _, err := svc.SetupWith(ctx, svc.SetupCode(), Credentials{Email: "root@example.org", Password: newPassword(), ClientIP: "192.0.2.10"},
			SetupChoices{ErrorReports: &choice})
		if err != nil {
			t.Fatal(err)
		}
		v, _ := svc.ErrorReports(ctx, admin)
		want := map[bool]string{true: ErrorReportsOn, false: ErrorReportsOff}[choice]
		if on, _ := rep.state(); v.State != want || on != choice {
			t.Fatalf("choice %v: state %q, reporter on %v", choice, v.State, on)
		}
	}
	// Without a choice, it stays open.
	svc, _ := authService(t)
	svc.reporter = &fakeReporter{available: true}
	if _, _, err := svc.Setup(ctx, svc.SetupCode(), Credentials{Email: "root@example.org", Password: newPassword(), ClientIP: "192.0.2.10"}); err != nil {
		t.Fatal(err)
	}
	if v, _ := svc.ErrorReports(ctx, admin); v.State != ErrorReportsUndecided {
		t.Fatalf("state %q", v.State)
	}
}
