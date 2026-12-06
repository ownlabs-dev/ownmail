package jmap

import (
	"encoding/base64"
	"html"
	"net/http"
	"regexp"
	"strings"

	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// The message as a page of its own, for the mail program in the browser:
// GET /jmap/view/<account>/<email>[?images=1]. Mail is untrusted, so the
// page is made harmless by its Content Security Policy rather than by
// rewriting it: "sandbox" gives it an origin of its own without scripts,
// forms or access to the mailbox area's session; styles inside the mail
// apply, pictures come only from the message itself (cid: parts turned
// into data: addresses) unless images=1 lets pictures from the internet
// load. Links open in a new tab. The answer's header
// X-Ownmail-Remote-Images says whether the message has pictures from the
// internet, so the page can offer to load them (a HEAD request answers
// the same header without the body).

const (
	viewPrefix        = "/jmap/view/"
	maxViewHTML       = 4 << 20
	maxInlineImage    = 2 << 20
	maxInlineTotal    = 10 << 20
	remoteImageHeader = "X-Ownmail-Remote-Images"
)

// metaRefresh: a page of its own may not move on by itself.
var metaRefresh = regexp.MustCompile(`(?is)<meta[^>]*http-equiv[^>]*>`)

var remoteImage = regexp.MustCompile(`(?i)(src|background)\s*=\s*["']?\s*https?:|url\(\s*["']?\s*https?:`)

func (h *Handler) view(w http.ResponseWriter, r *http.Request, s *session) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, viewPrefix), "/")
	if len(parts) != 2 {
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
	row, ok := emailRow(parts[1])
	if !found || !ok {
		problem(w, http.StatusNotFound, "about:blank", "Not found.")
		return
	}
	if !h.acquire(s.me.StorageID) {
		w.Header().Set("Retry-After", "5")
		problem(w, http.StatusTooManyRequests, "about:blank", "Too many requests at the same time.")
		return
	}
	defer h.release(s.me.StorageID)
	store := h.o.Backend.Store()
	items, err := store.MailItems(r.Context(), a.sid(), []string{row}, a.reader)
	if err != nil || len(items) != 1 {
		problem(w, http.StatusNotFound, "about:blank", "Not found.")
		return
	}
	page, remote := h.viewPage(items[0], queryValue(r.URL, "images") == "1")
	hd := w.Header()
	imgs := "data:"
	if queryValue(r.URL, "images") == "1" {
		imgs = "data: https: http:"
	}
	hd.Set("Content-Security-Policy", "sandbox allow-popups allow-popups-to-escape-sandbox; default-src 'none'; "+
		"style-src 'unsafe-inline'; img-src "+imgs+"; font-src data:; frame-ancestors 'self'; base-uri 'none'; form-action 'none'")
	hd.Set("Referrer-Policy", "no-referrer")
	hd.Set("Content-Type", "text/html; charset=utf-8")
	if remote {
		hd.Set(remoteImageHeader, "1")
	} else {
		hd.Set(remoteImageHeader, "0")
	}
	if r.Method == http.MethodHead {
		return
	}
	w.Write([]byte(page))
}

// viewPage makes the page of a message and tells whether it has pictures
// from the internet.
func (h *Handler) viewPage(it storage.MailItem, images bool) (string, bool) {
	f, err := h.o.Backend.Store().Open(it.Message)
	if err != nil {
		return pageOf(`<p></p>`), false
	}
	pm := parseMessage(f, parseOpts{body: true, valueLimit: maxViewHTML})
	f.Close()
	var body strings.Builder
	isHTML := false
	for _, p := range pm.htmlBody {
		if p.Type == "text/html" {
			isHTML = true
		}
	}
	if isHTML {
		for _, p := range pm.htmlBody {
			if p.Type == "text/html" {
				body.Write(p.value)
			} else if strings.HasPrefix(p.Type, "text/") {
				body.WriteString(textHTML(string(p.value)))
			}
		}
	} else {
		for _, p := range pm.textBody {
			if strings.HasPrefix(p.Type, "text/") {
				body.WriteString(textHTML(string(p.value)))
			}
		}
	}
	out := metaRefresh.ReplaceAllString(body.String(), "")
	remote := isHTML && remoteImage.MatchString(out)
	if isHTML {
		out = h.inlineImages(it, pm, out)
	}
	return pageOf(out), remote
}

// inlineImages replaces cid: references with the pictures themselves.
func (h *Handler) inlineImages(it storage.MailItem, pm *parsedMsg, doc string) string {
	if !strings.Contains(strings.ToLower(doc), "cid:") {
		return doc
	}
	total := 0
	for _, p := range pm.atts {
		if p.Cid == "" || !strings.HasPrefix(p.Type, "image/") || p.Size > maxInlineImage || total+int(p.Size) > maxInlineTotal {
			continue
		}
		ref := "cid:" + p.Cid
		if !strings.Contains(doc, ref) {
			continue
		}
		f, err := h.o.Backend.Store().Open(it.Message)
		if err != nil {
			continue
		}
		var buf strings.Builder
		pp := parseMessage(f, parseOpts{body: true, capture: p.PartID, out: &buf, outMax: maxInlineImage})
		f.Close()
		if !pp.captured {
			continue
		}
		total += buf.Len()
		typ := cleanType(p.Type)
		doc = strings.ReplaceAll(doc, ref, "data:"+typ+";base64,"+base64.StdEncoding.EncodeToString([]byte(buf.String())))
	}
	return doc
}

// textHTML shows plain text as HTML: escaped, lines kept, links usable.
var linkRe = regexp.MustCompile(`https?://[^\s<>"']+`)

func textHTML(s string) string {
	esc := html.EscapeString(s)
	esc = linkRe.ReplaceAllStringFunc(esc, func(u string) string {
		return `<a href="` + u + `" rel="noreferrer noopener">` + u + `</a>`
	})
	return `<div class="ownmail-text">` + esc + `</div>`
}

func pageOf(body string) string {
	return `<!doctype html><html><head><meta charset="utf-8"><base target="_blank">` +
		`<meta name="referrer" content="no-referrer">` +
		`<style>:root{color-scheme:light}html,body{margin:0;background:#fff;color:#111}` +
		`body{padding:16px;font:15px/1.5 system-ui,-apple-system,"Segoe UI",sans-serif;overflow-wrap:anywhere}` +
		`.ownmail-text{white-space:pre-wrap}img{max-width:100%;height:auto}</style></head><body>` +
		body + `</body></html>`
}
