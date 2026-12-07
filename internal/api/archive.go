package api

import (
	"io"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/control"
)

// The archive of a domain (#41): its settings, and looking into it.
// internal/control decides who may and records every look.

func (s *Server) archiveRoutes(mux *http.ServeMux) {
	d := "/api/mail/domains/{domain}"
	mux.HandleFunc("PUT "+d+"/archive", s.setMailDomainArchive)
	mux.HandleFunc("GET "+d+"/archive", s.searchMailArchive)
	mux.HandleFunc("GET "+d+"/archive/messages/{id}", s.archivedMailMessage)
	mux.HandleFunc("GET "+d+"/archive/export", s.exportMailArchive)
}

func (s *Server) setMailDomainArchive(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Years *int  `json:"years"`
		Hold  *bool `json:"hold"`
	}
	if !decodeJSON(w, r, &body, `{"years": 10, "hold": false}`) {
		return
	}
	if body.Years == nil || body.Hold == nil {
		writeError(w, http.StatusBadRequest, `say how many years mail is kept (0: none) and whether it is on hold: {"years": 10, "hold": false}`)
		return
	}
	v, err := s.Control.SetMailDomainArchive(r.Context(), actorOf(r), r.PathValue("domain"), control.MailDomainArchive{Years: *body.Years, Hold: *body.Hold})
	answer(w, http.StatusOK, v, err)
}

// archiveQuery reads q, after, before (dates, YYYY-MM-DD, or RFC 3339
// times) and cursor; before is the end of its day for a date.
func archiveQuery(w http.ResponseWriter, r *http.Request) (control.ArchiveQuery, bool) {
	v := r.URL.Query()
	q := control.ArchiveQuery{Text: v.Get("q"), Cursor: v.Get("cursor")}
	for _, f := range []struct {
		name string
		into *time.Time
		end  bool
	}{{"after", &q.After, false}, {"before", &q.Before, true}} {
		t := v.Get(f.name)
		if t == "" {
			continue
		}
		p, err := time.Parse(time.RFC3339, t)
		if err != nil {
			d, derr := time.Parse("2006-01-02", t)
			if derr != nil {
				writeError(w, http.StatusBadRequest, f.name+" is a date (2026-12-31) or a time (2026-12-31T23:00:00Z)")
				return q, false
			}
			if f.end {
				d = d.AddDate(0, 0, 1)
			}
			p = d
		}
		*f.into = p
	}
	return q, true
}

func (s *Server) searchMailArchive(w http.ResponseWriter, r *http.Request) {
	q, ok := archiveQuery(w, r)
	if !ok {
		return
	}
	v, err := s.Control.SearchMailArchive(r.Context(), actorOf(r), r.PathValue("domain"), q)
	answer(w, http.StatusOK, v, err)
}

func (s *Server) archivedMailMessage(w http.ResponseWriter, r *http.Request) {
	body, err := s.Control.ArchivedMailMessage(r.Context(), actorOf(r), r.PathValue("domain"), r.PathValue("id"))
	if err != nil {
		writeFailure(w, err)
		return
	}
	defer body.Close()
	h := w.Header()
	h.Set("Content-Type", "message/rfc822")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": "message-" + r.PathValue("id") + ".eml"}))
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	io.Copy(w, body)
}

func (s *Server) exportMailArchive(w http.ResponseWriter, r *http.Request) {
	q, ok := archiveQuery(w, r)
	if !ok {
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(exportIdle))
	ex, err := s.Control.ExportMailArchive(r.Context(), actorOf(r), r.PathValue("domain"), q)
	if err != nil {
		writeFailure(w, err)
		return
	}
	defer ex.Body.Close()
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": ex.FileName}))
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(idleDeadlineWriter{w: w, rc: rc}, ex.Body); err != nil {
		if r.Context().Err() == nil {
			slog.Warn("archive export stopped", "err", err)
		}
		panic(http.ErrAbortHandler)
	}
}
