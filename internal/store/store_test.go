package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ownlabs-dev/ablage/memstore"
)

var ctx = context.Background()

// eachStore runs fn on a store in memory and on SQLite.
func eachStore(t *testing.T, fn func(t *testing.T, s *Store)) {
	t.Run("memory", func(t *testing.T) {
		s, err := New(memstore.New())
		if err != nil {
			t.Fatal(err)
		}
		fn(t, s)
	})
	t.Run("sqlite", func(t *testing.T) {
		s, _ := open(t)
		fn(t, s)
	})
}

func open(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "ownmail.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, dir
}

func TestOpenCreatesPrivateFile(t *testing.T) {
	_, dir := open(t)
	fi, err := os.Stat(filepath.Join(dir, "ownmail.db"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
}

func TestReopenKeepsData(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "ownmail.db")
	s, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAdmin(ctx, "Admin@Example.com", signInUser(t, s, "admin@example.com"), true); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a, err := s.AdminByEmail(ctx, "admin@example.com")
	if err != nil || a.Email != "admin@example.com" {
		t.Fatalf("%+v %v", a, err)
	}
}

// An internationalized domain name is kept as its A-label.
func TestNormalizeDomainIDN(t *testing.T) {
	for in, want := range map[string]string{
		"bücher.de":        "xn--bcher-kva.de",
		"BÜCHER.de.":       "xn--bcher-kva.de",
		"xn--bcher-kva.de": "xn--bcher-kva.de",
		"Example.ORG":      "example.org",
	} {
		if got, err := NormalizeDomain(in); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"bü\xffcher.de", "bücher", "a\u200d.de"} {
		if got, err := NormalizeDomain(bad); err == nil {
			t.Errorf("%q accepted as %q", bad, got)
		}
	}
}
