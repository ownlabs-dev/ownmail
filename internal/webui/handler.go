// Package webui serves the two single-page apps of the web interface: the
// administration under /admin/ (dist/admin/index.html) and the area for
// mailbox users everywhere else (dist/index.html). Both share the files
// below /assets/. The built apps are only embedded with the "webui" build
// tag, so plain `go build` and `go test` work without running the web build
// first.
package webui

import (
	"bytes"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

const (
	indexFile      = "index.html"       // the mailbox users' app
	adminIndexFile = "admin/index.html" // the administration
	// AdminPath is where the administration is served.
	AdminPath = "/admin"
)

// reserved are path prefixes other handlers answer (the API, the mail
// service's web handler, settings for mail programs). Should a request
// for one of them reach this handler anyway, it gets 404 and never an
// app's page, so a mistyped API address doesn't answer with HTML.
var reserved = []string{"/api", "/account", "/dav", "/.well-known", "/mcp", "/oauth", "/jmap", "/mail/config-v1.1.xml", "/autodiscover"}

// isReserved tells whether p is one of the reserved prefixes or below one.
func isReserved(p string) bool {
	for _, r := range reserved {
		if p == r || strings.HasPrefix(p, r+"/") {
			return true
		}
	}
	return false
}

// isAdmin tells whether p belongs to the administration.
func isAdmin(p string) bool {
	return p == AdminPath || strings.HasPrefix(p, AdminPath+"/")
}

// ContentSecurityPolicy is sent with every answer of the web interface.
// Scripts and style sheets only come from OwnMail itself; index.html has
// no inline script.
const ContentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; " +
	"img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; " +
	"base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// placeholder is the page while no web interface is built in.
const placeholder = "OwnMail is running. The web interface is not included in this build; the administration API is available under /api.\n"

// Handler serves fsys as two single-page apps: existing files as they are,
// every other page address below /admin gets admin/index.html and every
// other one index.html, so deep links survive a reload. Reserved paths
// (the API, the mail service's own paths) are never answered here. A nil
// fsys, or one without both index files, means no app is built in: "/"
// answers a short note.
func Handler(fsys fs.FS) http.Handler {
	if fsys != nil && (!isFile(fsys, indexFile) || !isFile(fsys, adminIndexFile)) {
		fsys = nil
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", ContentSecurityPolicy)

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if isReserved(r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		if fsys == nil {
			if r.URL.Path != "/" {
				http.NotFound(w, r)
				return
			}
			h.Set("Content-Type", "text/plain; charset=utf-8")
			h.Set("Cache-Control", "no-cache")
			io.WriteString(w, placeholder)
			return
		}
		clean := path.Clean("/" + r.URL.Path)
		name := strings.TrimPrefix(clean, "/")
		if name == "" || !isFile(fsys, name) {
			// A script or style sheet that is gone (an older page after an
			// update) is not a page: no app in its place.
			if strings.HasPrefix(name, "assets/") {
				http.NotFound(w, r)
				return
			}
			name = indexFile
			if isAdmin(clean) {
				name = adminIndexFile
			}
		}
		switch {
		case name == indexFile || name == adminIndexFile:
			h.Set("Cache-Control", "no-cache")
		case strings.HasPrefix(name, "assets/"):
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		serveFile(w, r, fsys, name)
	})
}

func isFile(fsys fs.FS, name string) bool {
	info, err := fs.Stat(fsys, name)
	return err == nil && info.Mode().IsRegular()
}

func serveFile(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string) {
	f, err := fsys.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		// Not seekable (some fs.FS implementations): read it into memory.
		b, err := io.ReadAll(f)
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		rs = bytes.NewReader(b)
	}
	// ServeContent sets the content type from the extension and handles HEAD
	// and conditional requests; it never lists directories.
	http.ServeContent(w, r, name, time.Time{}, rs)
}
