package main

import (
	"net/http"
	"strings"

	"github.com/ownlabs-dev/ownmail/internal/api"
	"github.com/ownlabs-dev/ownmail/internal/control"
	"github.com/ownlabs-dev/ownmail/internal/mail/web"
	"github.com/ownlabs-dev/ownmail/internal/mcp"
)

// mailWebPaths are served by the mail service's web handler (package
// web): the mailbox's own account API, calendars and contacts, the
// mailbox's endpoint for AI programs and its authorization server, and the
// sending endpoint.
var mailWebPaths = append(append([]string{"/account/api/", "/dav", "/dav/", "/.well-known/caldav", "/.well-known/carddav", web.MCPPath, web.SendPrefix},
	web.OAuthPaths...), web.JMAPPaths...)

// handler routes the main HTTP listener:
//
//	/api/mcp                          the administration for AI programs
//	/api/oauth/..., and their         connecting programs to it with OAuth
//	/.well-known/oauth-...documents
//	/api/...                          the administration API
//	/account/api/, /dav, /mcp, /jmap/, the mail service's web handler
//	/send/
//	/.well-known/acme-challenge/...   the mail host's certificate (HTTP-01)
//	/.well-known/ownmail-probe/...    the token of a running check from outside
//	autoconfig and autodiscover paths settings for mail programs
//	/admin, /admin/...                the administration (web interface)
//	everything else                   mailbox users' own area (web interface)
func handler(apiSrv *api.Server, svc *control.Service, mailWeb, ui http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/api/", apiSrv.Handler())
	mux.Handle("/api", http.RedirectHandler("/api/", http.StatusMovedPermanently))
	mux.Handle(mcp.Path, mcp.Handler(svc, version))
	oauth := apiSrv.OAuthHandler()
	for _, p := range []string{control.OAuthBasePath + "/", control.OAuthServerMetadataPath, control.OAuthResourceMetadataPath} {
		mux.Handle(p, oauth)
	}
	mw := forwardedFor(apiSrv, mailWeb)
	for _, p := range mailWebPaths {
		mux.Handle(p, mw)
	}
	mux.Handle("/", ui)
	return svc.ReachTokenHandler(svc.MailChallengeHandler(apiSrv.MailSetupHandler(mux)))
}

// forwardedFor hands requests to the mail service's web handler with
// exactly one X-Forwarded-For entry: the client's address as the trusted
// proxies tell it (api.Server.ClientIP). The web handler believes the
// right-most entry (it was written for a socket only the local web server
// could reach), so whatever the client sent itself is dropped here.
func forwardedFor(apiSrv *api.Server, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := apiSrv.ClientIP(r)
		r = r.Clone(r.Context())
		r.Header.Del("X-Forwarded-For")
		if ip != "" && !strings.ContainsAny(ip, ",\r\n") {
			r.Header.Set("X-Forwarded-For", ip)
		}
		next.ServeHTTP(w, r)
	})
}
