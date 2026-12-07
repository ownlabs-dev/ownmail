package server

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// The archive of the domains (#41) on the admin socket: search, one
// message, an export of what matches. Who may ask is decided by the
// control plane, which also records every look into it.

// maxArchiveExport bounds the messages of one export.
const maxArchiveExport = 50_000

func (s *Server) archiveRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+config.PathArchive, s.handleArchive)
	mux.HandleFunc("GET "+config.PathArchiveMsg, s.handleArchivedMessage)
	mux.HandleFunc("GET "+config.PathArchiveZip, s.handleArchiveExport)
}

// archiveQuery reads a search from the query string.
func archiveQuery(r *http.Request) (storage.ArchiveQuery, error) {
	v := r.URL.Query()
	q := storage.ArchiveQuery{Domain: v.Get("domain"), Text: v.Get("q"), Cursor: v.Get("cursor")}
	if !config.ValidDomain(q.Domain) {
		return q, errors.New("domain not valid")
	}
	if len(q.Text) > 200 {
		return q, errors.New("search text too long")
	}
	for _, f := range []struct {
		name string
		into *time.Time
	}{{"after", &q.After}, {"before", &q.Before}} {
		if t := v.Get(f.name); t != "" {
			p, err := time.Parse(time.RFC3339, t)
			if err != nil {
				return q, fmt.Errorf("%s is not a time", f.name)
			}
			*f.into = p
		}
	}
	return q, nil
}

func (s *Server) handleArchive(w http.ResponseWriter, r *http.Request) {
	q, err := archiveQuery(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	res, err := s.store.SearchArchive(r.Context(), q)
	if errors.Is(err, storage.ErrInvalidName) {
		http.Error(w, "cursor not valid", http.StatusBadRequest)
		return
	}
	if err != nil {
		s.internalError(w, "archive search", err)
		return
	}
	writeJSON(w, res)
}

func (s *Server) handleArchivedMessage(w http.ResponseWriter, r *http.Request) {
	domain, id := r.URL.Query().Get("domain"), r.URL.Query().Get("id")
	_, f, err := s.store.OpenArchived(r.Context(), domain, id)
	if errors.Is(err, storage.ErrNotArchived) {
		http.Error(w, "no such archived message", http.StatusNotFound)
		return
	}
	if err != nil {
		s.internalError(w, "archived message", err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "message/rfc822")
	io.Copy(w, f)
}

func (s *Server) handleArchiveExport(w http.ResponseWriter, r *http.Request) {
	q, err := archiveQuery(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	q.Cursor = ""
	w.Header().Set("Content-Type", "application/zip")
	zw := zip.NewWriter(w)
	n := 0
	fail := func(err error) {
		if !errors.Is(err, context.Canceled) {
			s.log.Error("mail: archive export failed", "domain", q.Domain, "err", err)
		}
		// The zip is incomplete: cut the connection so the reader sees an
		// error instead of a short file.
		panic(http.ErrAbortHandler)
	}
	for n < maxArchiveExport {
		res, err := s.store.SearchArchive(r.Context(), q)
		if err != nil {
			fail(err)
		}
		for _, e := range res.Entries {
			if err := s.exportArchived(r.Context(), zw, q.Domain, e); err != nil {
				fail(err)
			}
			n++
		}
		if res.Next == "" {
			break
		}
		q.Cursor = res.Next
	}
	if err := zw.Close(); err != nil {
		fail(err)
	}
	s.log.Info("mail: archive exported", "domain", q.Domain, "messages", n)
}

// exportArchived writes one archived message into the zip, named by when
// it was archived, the way it went and its id.
func (s *Server) exportArchived(ctx context.Context, zw *zip.Writer, domain string, e config.ArchiveEntry) error {
	_, f, err := s.store.OpenArchived(ctx, domain, e.ID)
	if errors.Is(err, storage.ErrNotArchived) {
		return nil // removed meanwhile
	}
	if err != nil {
		return err
	}
	defer f.Close()
	name := fmt.Sprintf("%s/%s-%s-%s.eml", strings.ReplaceAll(e.Mailbox, "/", "_"), e.Archived.UTC().Format("2006-01-02T150405Z"), e.Direction, e.ID)
	zf, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: e.Archived})
	if err != nil {
		return err
	}
	_, err = io.Copy(zf, f)
	return err
}

// sweepArchive removes, once an hour, archived messages past their
// domain's years.
func (s *Server) sweepArchive(ctx context.Context) {
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		keep := func(domain string) (int, bool, bool) {
			d, ok := s.Directory().Domain(domain)
			if !ok {
				return 0, false, false
			}
			return d.ArchiveYears, d.ArchiveHold, true
		}
		if n, err := s.store.SweepArchive(ctx, keep, 10_000); err != nil {
			if ctx.Err() == nil {
				s.log.Error("mail: archive sweep", "err", err)
			}
		} else if n > 0 {
			s.log.Info("mail: archived messages past their time removed", "messages", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
