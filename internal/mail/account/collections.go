package account

import (
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/ownlabs-dev/ownmail/internal/mail/dav"
	"github.com/ownlabs-dev/ownmail/internal/mail/davobj"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// Calendars and address books in the self-service area: a list, and the
// upload (.ics, .vcf) and download of one collection. Programs use the
// mail service's DAV tree (package dav) for everything else.

type collectionView struct {
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Color       string `json:"color"`
	Objects     int    `json:"objects"`
	Bytes       int64  `json:"bytes"`
	// Shares are the mailboxes it is shared with.
	Shares []shareView `json:"shares"`
	// Groups are the forwarding addresses it is shared with.
	Groups []groupShareView `json:"groups"`
}

func (h *Handler) collections(w http.ResponseWriter, r *http.Request, s *session) {
	st := h.opts.Backend.Store()
	if err := st.EnsureDefaultDAVCollections(r.Context(), s.mailbox.StorageID); err != nil {
		h.fail(w, err)
		return
	}
	list, err := st.DAVCollections(r.Context(), s.mailbox.StorageID, "")
	if err != nil {
		h.fail(w, err)
		return
	}
	shares, err := st.DAVSharesOf(r.Context(), s.mailbox.StorageID)
	if err != nil {
		h.fail(w, err)
		return
	}
	byColl := sharesByCollection(shares)
	dir := h.opts.Backend.Directory()
	out := struct {
		Collections []collectionView `json:"collections"`
		MaxFileSize int              `json:"max_file_bytes"`
		MaxShares   int              `json:"max_shares"`
	}{Collections: []collectionView{}, MaxFileSize: davobj.MaxFileBytes, MaxShares: storage.MaxDAVSharesPerCollection}
	for _, c := range list {
		name := c.DisplayName
		if name == "" {
			name = c.Name
		}
		groups, err := st.DAVGroupShares(r.Context(), s.mailbox.StorageID, c.ID)
		if err != nil {
			h.fail(w, err)
			return
		}
		gv := []groupShareView{}
		for _, g := range groups {
			gv = append(gv, groupShareView{Address: g.Group, Access: g.Access, Active: h.groupOfOrganisation(dir, s, g.Group)})
		}
		out.Collections = append(out.Collections, collectionView{Kind: c.Kind, Name: c.Name, DisplayName: name, Color: c.Color, Objects: c.Objects, Bytes: c.Bytes,
			Shares: h.shareViews(dir, s.mailbox.StorageID, byColl[c.ID]), Groups: gv})
	}
	writeJSON(w, http.StatusOK, out)
}

// collectionOf finds the collection named in the path; on failure it has
// answered.
func (h *Handler) collectionOf(w http.ResponseWriter, r *http.Request, s *session) (storage.DAVCollection, bool) {
	kind := r.PathValue("kind")
	if kind != davobj.Calendar && kind != davobj.AddressBook {
		writeCoded(w, http.StatusNotFound, "collection_gone", "That calendar or address book doesn't exist (anymore).")
		return storage.DAVCollection{}, false
	}
	c, err := h.opts.Backend.Store().DAVCollection(r.Context(), s.mailbox.StorageID, kind, r.PathValue("name"))
	if errors.Is(err, storage.ErrNoCollection) || errors.Is(err, storage.ErrInvalidID) {
		writeCoded(w, http.StatusNotFound, "collection_gone", "That calendar or address book doesn't exist (anymore).")
		return c, false
	}
	if err != nil {
		h.fail(w, err)
		return c, false
	}
	return c, true
}

func (h *Handler) exportCollection(w http.ResponseWriter, r *http.Request, s *session) {
	c, ok := h.collectionOf(w, r, s)
	if !ok {
		return
	}
	title := c.DisplayName
	if title == "" {
		title = c.Name
	}
	hd := w.Header()
	hd.Set("Content-Type", dav.ExportType(c.Kind))
	hd.Set("Content-Disposition", `attachment; filename="`+dav.ExportFileName(title, c.Kind)+`"`)
	w.WriteHeader(http.StatusOK)
	if err := dav.Export(r.Context(), h.opts.Backend.Store(), c, w); err != nil {
		h.log.Error("mail: download of a calendar or address book failed", "err", err)
	}
}

func (h *Handler) importCollection(w http.ResponseWriter, r *http.Request, s *session) {
	c, ok := h.collectionOf(w, r, s)
	if !ok {
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, davobj.MaxFileBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeCoded(w, http.StatusRequestEntityTooLarge, "file_too_large", "The file is larger than {max} MB. Split it into smaller files.", "max", strconv.Itoa(davobj.MaxFileBytes>>20))
		} else {
			writeCoded(w, http.StatusBadRequest, "file_unreadable", "The file couldn't be read.")
		}
		return
	}
	res, err := dav.Import(r.Context(), h.opts.Backend.Store(), c, data)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, res)
	case davobj.IsInvalid(err):
		if c.Kind == davobj.AddressBook {
			writeCoded(w, http.StatusBadRequest, "file_not_contacts", "This file can't be read as contacts. Choose a file ending in .vcf.")
		} else {
			writeCoded(w, http.StatusBadRequest, "file_not_calendar", "This file can't be read as a calendar. Choose a file ending in .ics.")
		}
	case errors.Is(err, storage.ErrOverQuota):
		writeJSON(w, http.StatusInsufficientStorage, struct {
			dav.ImportResult
			Error string `json:"error"`
		}{res, "Your mailbox is full. " + importedSoFar(res) + "Delete mail or entries you no longer need and try again."})
	case errors.Is(err, storage.ErrTooManyObjects):
		writeJSON(w, http.StatusInsufficientStorage, struct {
			dav.ImportResult
			Error string `json:"error"`
		}{res, "This calendar or address book holds as many entries as it can. " + importedSoFar(res)})
	default:
		h.fail(w, err)
	}
}

func importedSoFar(res dav.ImportResult) string {
	n := res.Added + res.Replaced
	switch n {
	case 0:
		return "Nothing was imported. "
	case 1:
		return "1 entry was imported before that. "
	}
	return strconv.Itoa(n) + " entries were imported before that. "
}
