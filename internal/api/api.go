// Package api is the HTTP front door of OwnMail's administration: it
// authenticates requests, decodes them, calls internal/control and encodes
// the result. Permissions are decided by internal/control, not here.
//
// The mail routes live below /api/mail/...; their paths and JSON shapes
// are kept stable for the web interface.
package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/control"
)

// maxJSONBytes caps request bodies that are JSON.
const maxJSONBytes = 1 << 20

// The session secret is kept in SecureSessionCookie (see secureCookie): the
// prefix makes the browser insist on Secure, Path=/ and no Domain, so no
// other host or plain-HTTP page can set or overwrite it. Over plain HTTP to
// localhost (local development) or with InsecureHTTP it is SessionCookie.
const (
	SessionCookie       = "ownmail_session"
	SecureSessionCookie = "__Host-ownmail_session"
)

// CSRFHeader must be sent (with value "1") on every changing request that
// is authenticated by the session cookie. Other sites cannot set custom
// headers without a CORS preflight, which this API never allows.
const CSRFHeader = "X-Ownmail-Request"

// BuildHeader carries Server.Build on every API answer: the web app reloads
// itself when it changes (after an update).
const BuildHeader = "X-Ownmail-Build"

// Server exposes internal/control over HTTP.
type Server struct {
	Control *control.Service
	// Build names the embedded web app (webui.Build); "" sends no
	// BuildHeader.
	Build string
	// TrustedProxies may set X-Forwarded-For and X-Forwarded-Proto (the
	// reverse proxy in front of OwnMail). Requests from anywhere else are
	// taken as they are.
	TrustedProxies []netip.Prefix
	// InsecureHTTP lets the session cookie work over plain HTTP on any
	// host (-insecure-http). Without it the cookie is Secure with the
	// __Host- prefix unless the request is for localhost or a loopback
	// address, so it is protected even when the reverse proxy is not in
	// TrustedProxies.
	InsecureHTTP bool

	// lastUntrusted is when untrustedForward last logged (Unix seconds).
	lastUntrusted atomic.Int64
}

// untrustedWarnEvery is how often a request with forwarding headers from a
// peer that is not a trusted proxy is logged.
const untrustedWarnEvery = 10 * time.Minute

// untrustedForward logs, at most every untrustedWarnEvery, that a request
// with X-Forwarded-For or X-Forwarded-Proto came from a peer that is not a
// trusted proxy: OwnMail is probably behind a reverse proxy without
// -trusted-proxies, so every client looks like the proxy (and shares its
// sign-in limits).
func (s *Server) untrustedForward(r *http.Request, peer netip.Addr) {
	if r.Header.Get("X-Forwarded-For") == "" && r.Header.Get("X-Forwarded-Proto") == "" {
		return
	}
	now := time.Now().Unix()
	last := s.lastUntrusted.Load()
	if now-last < int64(untrustedWarnEvery/time.Second) || !s.lastUntrusted.CompareAndSwap(last, now) {
		return
	}
	slog.Warn("a request with X-Forwarded-For or X-Forwarded-Proto came from an address that is not a trusted proxy; "+
		"if OwnMail runs behind a reverse proxy, set -trusted-proxies (OWNMAIL_TRUSTED_PROXIES) to its address, "+
		"or every client looks like the proxy and shares its sign-in limits", "peer", peer.String())
}

// routeGroups registers every group of routes. A new group is a new file
// with a method like these, added here.
var routeGroups = []func(*Server, *http.ServeMux){
	(*Server).sessionRoutes,
	(*Server).settingsRoutes,
	(*Server).mailRoutes,
	(*Server).mailTransferRoutes,
	(*Server).archiveRoutes,
	(*Server).filteredRoutes,
	(*Server).mailQueueRoutes,
	(*Server).mailAccountRoutes,
	(*Server).mailRulesRoutes,
	(*Server).tokenRoutes,
	(*Server).oauthRoutes,
	(*Server).backupRoutes,
	(*Server).mailRestoreRoutes,
	(*Server).updateRoutes,
}

// Handler returns the API routes (everything below /api/).
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, register := range routeGroups {
		register(s, mux)
	}
	// Anything else below /api/ is a JSON 404, like every other API error.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "no such API endpoint")
	})
	return apiHeaders(s.Build, s.authenticate(mux))
}

// apiContentSecurityPolicy is sent with every API answer. They are data,
// never a page, so nothing in them may load or run and no page may frame
// them.
const apiContentSecurityPolicy = "default-src 'none'; frame-ancestors 'none'"

func apiHeaders(build string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", apiContentSecurityPolicy)
		if build != "" {
			h.Set(BuildHeader, build)
		}
		h.Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

type actorKey struct{}

// actorOf returns the authenticated actor, or the zero Actor (which
// internal/control refuses with Unauthenticated).
func actorOf(r *http.Request) control.Actor {
	a, _ := r.Context().Value(actorKey{}).(control.Actor)
	return a
}

// authenticate resolves the actor from an access token (bearerActor) or
// the session cookie. A stale cookie just means nobody is signed in.
// Changing requests must come from the same site, and those signed in with
// the cookie must carry the CSRF header.
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor, done := s.bearerActor(w, r)
		if done {
			return
		}
		if actor.Via != "" {
			// No cookie and no CSRF check: a token is never sent by a
			// browser on its own.
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), actorKey{}, actor)))
			return
		}
		if secret := s.sessionSecret(w, r); secret != "" {
			a, err := s.Control.SessionActor(r.Context(), secret)
			if err == nil {
				actor = a
			} else if control.KindOf(err) != control.Unauthenticated {
				writeFailure(w, err)
				return
			}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if origin := r.Header.Get("Origin"); origin != "" && !sameHost(origin, r.Host) {
				writeError(w, http.StatusForbidden, "requests from other web sites are not allowed")
				return
			}
			if actor.Via == control.ViaSession && r.Header.Get(CSRFHeader) != "1" {
				writeError(w, http.StatusForbidden, "this request is missing the "+CSRFHeader+" header")
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), actorKey{}, actor)))
	})
}

func sameHost(origin, host string) bool {
	u, err := url.Parse(origin)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, host)
}

// ParseTrustedProxies parses -trusted-proxies: CIDRs or single addresses,
// separated by commas.
func ParseTrustedProxies(v string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if p, err := netip.ParsePrefix(part); err == nil {
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(part)
		if err != nil {
			return nil, err
		}
		out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
	}
	return out, nil
}

func (s *Server) trusted(ip netip.Addr) bool {
	ip = ip.Unmap()
	for _, p := range s.TrustedProxies {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

func peerAddr(r *http.Request) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return ip.Unmap().WithZone(""), true
}

// ClientIP is the address of the client of r: the direct peer, or, when the
// peer is a trusted proxy, the right-most address in X-Forwarded-For that is
// not a trusted proxy itself (entries further left come from the client and
// are ignored).
func (s *Server) ClientIP(r *http.Request) string {
	peer, ok := peerAddr(r)
	if !ok {
		return r.RemoteAddr
	}
	if !s.trusted(peer) {
		s.untrustedForward(r, peer)
		return peer.String()
	}
	var hops []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(v, ",")...)
	}
	for i := len(hops) - 1; i >= 0; i-- {
		ip, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil || ip.Zone() != "" {
			break
		}
		ip = ip.Unmap()
		if !s.trusted(ip) {
			return ip.String()
		}
	}
	return peer.String()
}

// IsHTTPS tells whether the client reached OwnMail over HTTPS: directly, or
// through a trusted proxy that says so.
func (s *Server) IsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	peer, ok := peerAddr(r)
	if ok && !s.trusted(peer) {
		s.untrustedForward(r, peer)
	}
	return ok && s.trusted(peer) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// secureCookie tells whether the session cookie is Secure with the __Host-
// prefix: over HTTPS always, and over plain HTTP too unless the request is
// for localhost or a loopback address or InsecureHTTP is set. Plain HTTP to
// a real name means a reverse proxy in front that terminates HTTPS (one
// that is not in TrustedProxies, or OwnMail could tell).
func (s *Server) secureCookie(r *http.Request) bool {
	if s.IsHTTPS(r) {
		return true
	}
	return !s.InsecureHTTP && !localHost(r.Host)
}

// warnPlainHTTP logs that a sign-in from a page opened over plain HTTP
// cannot last: the browser drops the secure cookie, so the person is back
// at the sign-in screen without an error. The page's own address (Origin)
// tells; the connection does not, since a proxy that is not trusted may
// terminate HTTPS in front. Called only after a right password or setup
// code, so strangers cannot fill the log.
func (s *Server) warnPlainHTTP(r *http.Request) {
	if !s.secureCookie(r) || !strings.HasPrefix(strings.ToLower(r.Header.Get("Origin")), "http://") {
		return
	}
	slog.Warn("an administrator signed in at an http:// address, so the browser does not keep the sign-in and asks for it again; " +
		"open OwnMail over HTTPS (through a reverse proxy) or, only for a test setup, set -insecure-http (OWNMAIL_INSECURE_HTTP=true)")
}

// localHost: host (with or without port) is localhost, a name below
// .localhost or a loopback address.
func localHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback()
}

// sessionCookieName is the cookie that holds the session for r.
func (s *Server) sessionCookieName(r *http.Request) string {
	if s.secureCookie(r) {
		return SecureSessionCookie
	}
	return SessionCookie
}

// sessionSecret returns the session cookie value of r, or "". Where the
// cookie is secure, one under the plain name is ignored and removed: it was
// set without the protection of the prefix.
func (s *Server) sessionSecret(w http.ResponseWriter, r *http.Request) string {
	if s.secureCookie(r) {
		if _, err := r.Cookie(SessionCookie); err == nil {
			writeSessionCookie(w, SessionCookie, "", -1, true)
		}
	}
	c, err := r.Cookie(s.sessionCookieName(r))
	if err != nil {
		return ""
	}
	return c.Value
}

// OAuthHandler serves the authorization server for programs connecting
// to /api/mcp (control.OAuthHandler) with this server's session cookie
// and client addresses.
func (s *Server) OAuthHandler() http.Handler {
	return s.Control.OAuthHandler(func(r *http.Request) string {
		c, err := r.Cookie(s.sessionCookieName(r))
		if err != nil {
			return ""
		}
		return c.Value
	}, s.ClientIP)
}

func writeSessionCookie(w http.ResponseWriter, name, value string, maxAge int, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
	})
}

// setSessionCookie stores the session secret. The cookie may live as long
// as a session can; internal/control ends idle sessions earlier.
func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, secret string) {
	s.warnPlainHTTP(r)
	writeSessionCookie(w, s.sessionCookieName(r), secret, int(control.SessionLifetime/time.Second), s.secureCookie(r))
}

func (s *Server) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	writeSessionCookie(w, s.sessionCookieName(r), "", -1, s.secureCookie(r))
}

// decodeJSON reads a JSON body into v; on failure it answers 400 with
// example as a hint and returns false.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any, example string) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBytes)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "request body must be JSON like "+example)
		return false
	}
	return true
}

// writeFailure maps a service error to an HTTP answer. Internal errors are
// logged, never sent to the client.
func writeFailure(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch control.KindOf(err) {
	case control.NotFound:
		status = http.StatusNotFound
	case control.Invalid:
		status = http.StatusBadRequest
	case control.Conflict:
		status = http.StatusConflict
	case control.NotSynced:
		status = http.StatusBadGateway
	case control.Forbidden:
		status = http.StatusForbidden
	case control.Unauthenticated:
		status = http.StatusUnauthorized
	case control.Throttled:
		status = http.StatusTooManyRequests
	case control.Unavailable:
		status = http.StatusBadGateway
	case control.TooLarge:
		status = http.StatusRequestEntityTooLarge
	case control.NoSpace:
		status = http.StatusInsufficientStorage
	default:
		slog.Error("request failed", "err", err)
		writeError(w, status, "something went wrong on the server")
		return
	}
	if code := errorCode(err); code != "" {
		writeJSON(w, status, errorBody{Error: capitalize(err.Error()), Code: code, Params: control.ParamsOf(err)})
		return
	}
	writeError(w, status, err.Error())
}

// errorCode is the "code" answered with err: its own, or not_applied for a
// change that is saved while the mail server catches up (502, like an
// outside service that failed, which has no code).
func errorCode(err error) string {
	if code := control.CodeOf(err); code != "" {
		return code
	}
	if control.KindOf(err) == control.NotSynced {
		return control.CodeNotApplied
	}
	return ""
}

// errorBody is an error answer: the message in English, and for many a
// machine-readable "code" with the message's named values in "params", so
// a program (the web) can word it in the person's language.
type errorBody struct {
	Error  string            `json:"error"`
	Code   string            `json:"code,omitempty"`
	Params map[string]string `json:"params,omitempty"`
}

// writeErrorCode is writeError with a machine-readable "code".
func writeErrorCode(w http.ResponseWriter, status int, msg, code string) {
	writeJSON(w, status, errorBody{Error: capitalize(msg), Code: code})
}

// capitalize: messages are shown to people as they are; Go errors start lowercase.
func capitalize(msg string) string {
	if msg == "" {
		return msg
	}
	return strings.ToUpper(msg[:1]) + msg[1:]
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": capitalize(msg)})
}
