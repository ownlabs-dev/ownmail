package jmap

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Blobs: a whole message ("m<row>"), a part of one ("m<row>_<part>", the
// part id with "-" for "."), or an upload ("u<random>"). Uploads live in
// the storage's temporary directory for uploadLifetime and belong to the
// account they were uploaded to.

const (
	uploadLifetime      = time.Hour
	maxUploadsPerBox    = 100
	maxUploadBytesTotal = 200 << 20
)

type upload struct {
	sid, file, typ string
	size           int64
	expires        time.Time
}

type uploads struct {
	dir string
	now func() time.Time

	mu      sync.Mutex
	list    map[string]*upload // blob id → upload
	running map[string]int     // storage id → uploads in progress
}

func newUploads(dir string, now func() time.Time) *uploads {
	return &uploads{dir: dir, now: now, list: map[string]*upload{}, running: map[string]int{}}
}

func (u *uploads) get(sid, id string) (*upload, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	up, ok := u.list[id]
	if !ok || up.sid != sid || u.now().After(up.expires) {
		return nil, false
	}
	return up, true
}

func (u *uploads) expire() {
	u.mu.Lock()
	defer u.mu.Unlock()
	now := u.now()
	for id, up := range u.list {
		if now.After(up.expires) {
			os.Remove(up.file)
			delete(u.list, id)
		}
	}
}

func (u *uploads) clear() {
	u.mu.Lock()
	defer u.mu.Unlock()
	for id, up := range u.list {
		os.Remove(up.file)
		delete(u.list, id)
	}
}

// room tells whether an account may upload size more bytes.
func (u *uploads) room(sid string, size int64) bool {
	n, total := 0, size
	now := u.now()
	for _, up := range u.list {
		if up.sid == sid && !now.After(up.expires) {
			n++
			total += up.size
		}
	}
	return n < maxUploadsPerBox && total <= maxUploadBytesTotal
}

func randomID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (h *Handler) upload(w http.ResponseWriter, r *http.Request, s *session) {
	rest := strings.TrimPrefix(r.URL.Path, uploadPrefix)
	accountID := strings.TrimSuffix(rest, "/")
	var a account
	found := false
	for _, x := range h.accounts(s) {
		if x.id() == accountID {
			a, found = x, true
		}
	}
	if !found {
		problem(w, http.StatusNotFound, "about:blank", "There is no such account.")
		return
	}
	if !a.mayWrite() {
		problem(w, http.StatusForbidden, "about:blank", "This account is read only.")
		return
	}
	u := h.blobs
	u.mu.Lock()
	if u.running[s.me.StorageID] >= maxConcurrentUp {
		u.mu.Unlock()
		problem(w, http.StatusTooManyRequests, "urn:ietf:params:jmap:error:limit", "Too many uploads at the same time.", "limit", "maxConcurrentUpload")
		return
	}
	u.running[s.me.StorageID]++
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		if u.running[s.me.StorageID]--; u.running[s.me.StorageID] <= 0 {
			delete(u.running, s.me.StorageID)
		}
		u.mu.Unlock()
	}()
	limit := int64(maxUploadBytes)
	if m := s.dir.Limits().MaxMessageBytes; m > 0 && m < limit {
		limit = m
	}
	f, err := os.CreateTemp(u.dir, "jmap-upload-*")
	if err != nil {
		h.log.Error("jmap: upload", "err", err)
		problem(w, http.StatusInternalServerError, "about:blank", "The file could not be stored.")
		return
	}
	n, err := io.Copy(f, io.LimitReader(r.Body, limit+1))
	f.Close()
	if err != nil || n > limit {
		os.Remove(f.Name())
		if n > limit || errors.As(err, new(*http.MaxBytesError)) {
			problem(w, http.StatusRequestEntityTooLarge, "urn:ietf:params:jmap:error:limit", "The file is too large.", "limit", "maxSizeUpload")
			return
		}
		problem(w, http.StatusBadRequest, "about:blank", "The file could not be read.")
		return
	}
	typ := cleanType(r.Header.Get("Content-Type"))
	id := "u" + randomID()
	u.mu.Lock()
	if !u.room(a.sid(), n) {
		u.mu.Unlock()
		os.Remove(f.Name())
		problem(w, http.StatusRequestEntityTooLarge, "urn:ietf:params:jmap:error:limit", "Too many files are waiting to be used; try again in an hour.", "limit", "maxSizeUpload")
		return
	}
	u.list[id] = &upload{sid: a.sid(), file: f.Name(), typ: typ, size: n, expires: u.now().Add(uploadLifetime)}
	u.mu.Unlock()
	writeJSON(w, http.StatusCreated, map[string]any{"accountId": a.id(), "blobId": id, "type": typ, "size": n})
}

// cleanType is a media type without parameters, or
// application/octet-stream.
func cleanType(s string) string {
	mt, _, err := mime.ParseMediaType(s)
	if err != nil || !strings.Contains(mt, "/") || len(mt) > 200 {
		return "application/octet-stream"
	}
	return strings.ToLower(mt)
}

// blob is a blob's content.
type blob struct {
	data []byte
	typ  string
	name string
}

var errNoBlob = errors.New("no such blob")

// readBlob reads a blob of an account, at most max bytes (errTooBig when
// larger).
func (h *Handler) readBlob(ctx context.Context, a account, id string, max int64) (blob, error) {
	store := h.o.Backend.Store()
	switch {
	case strings.HasPrefix(id, "u"):
		up, ok := h.blobs.get(a.sid(), id)
		if !ok {
			return blob{}, errNoBlob
		}
		if up.size > max {
			return blob{}, errTooBig
		}
		b, err := os.ReadFile(up.file)
		if err != nil {
			return blob{}, errNoBlob
		}
		return blob{data: b, typ: up.typ}, nil
	case strings.HasPrefix(id, "m"):
		row, part, _ := strings.Cut(id[1:], "_")
		if !validID(row) {
			return blob{}, errNoBlob
		}
		items, err := store.MailItems(ctx, a.sid(), []string{row}, a.reader)
		if err != nil || len(items) != 1 {
			return blob{}, errNoBlob
		}
		f, err := store.Open(items[0].Message)
		if err != nil {
			return blob{}, errNoBlob
		}
		defer f.Close()
		if part == "" {
			if items[0].Size > max {
				return blob{}, errTooBig
			}
			b, err := io.ReadAll(io.LimitReader(f, max+1))
			if err != nil {
				return blob{}, err
			}
			return blob{data: b, typ: "message/rfc822"}, nil
		}
		pid := strings.ReplaceAll(part, "-", ".")
		var buf bytes.Buffer
		pm := parseMessage(f, parseOpts{body: true, capture: pid, out: &buf, outMax: max})
		if pm.captureBig {
			return blob{}, errTooBig
		}
		if !pm.captured {
			return blob{}, errNoBlob
		}
		bp := pm.root.find(pid)
		b := blob{data: buf.Bytes()}
		if bp != nil {
			b.typ, b.name = bp.Type, bp.Name
		}
		return b, nil
	}
	return blob{}, errNoBlob
}

var errTooBig = errors.New("blob too large")

func (h *Handler) download(w http.ResponseWriter, r *http.Request, s *session) {
	// Downloads are read into memory: they count as requests.
	if !h.acquire(s.me.StorageID) {
		w.Header().Set("Retry-After", "5")
		problem(w, http.StatusTooManyRequests, "urn:ietf:params:jmap:error:limit", "Too many requests at the same time.", "limit", "maxConcurrentRequests")
		return
	}
	defer h.release(s.me.StorageID)
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, downloadPrefix), "/", 3)
	if len(parts) < 2 {
		problem(w, http.StatusNotFound, "about:blank", "Not found.")
		return
	}
	var a account
	found := false
	for _, x := range h.accounts(s) {
		if x.id() == parts[0] {
			a, found = x, true
		}
	}
	if !found || !validID(parts[1]) {
		problem(w, http.StatusNotFound, "about:blank", "Not found.")
		return
	}
	b, err := h.readBlob(r.Context(), a, parts[1], maxScanBytes)
	switch {
	case errors.Is(err, errNoBlob):
		problem(w, http.StatusNotFound, "about:blank", "Not found.")
		return
	case errors.Is(err, errTooBig):
		problem(w, http.StatusRequestEntityTooLarge, "about:blank", "This file is too large to download here.")
		return
	case err != nil:
		h.log.Error("jmap: download", "err", err)
		problem(w, http.StatusInternalServerError, "about:blank", "The file could not be read.")
		return
	}
	name := ""
	if len(parts) == 3 {
		name = parts[2]
	}
	if name == "" {
		name = b.name
	}
	typ := b.typ
	if t := queryValue(r.URL, "type"); t != "" {
		typ = cleanType(t)
	}
	if typ == "" {
		typ = "application/octet-stream"
	}
	hd := w.Header()
	hd.Set("Content-Type", typ)
	// Never shown as a page of this site: mail is untrusted.
	hd.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	disp := "attachment"
	if name != "" {
		if d := mime.FormatMediaType("attachment", map[string]string{"filename": cleanFileName(name)}); d != "" {
			disp = d
		}
	}
	hd.Set("Content-Disposition", disp)
	hd.Set("Content-Length", strconv.Itoa(len(b.data)))
	if r.Method == http.MethodHead {
		return
	}
	w.Write(b.data)
}

func cleanFileName(s string) string {
	s = filepath.Base(strings.ReplaceAll(s, "\\", "/"))
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if len(s) > 255 {
		s = s[:255]
	}
	return s
}
