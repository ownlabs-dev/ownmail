// Package mcp is the administration's endpoint for AI programs (Model
// Context Protocol) at /api/mcp: it authenticates requests with an admin's
// access token, turns tool calls into calls to internal/control and the
// results back into tool output. Like the HTTP API it decides nothing about
// permissions; internal/control does.
//
// It is separate from the MCP endpoint of every mailbox at /mcp
// (internal/mail/mcpd), which works on one mailbox's mail with an app
// password or a program connected to the mailbox. This one manages the
// server: domains, mailboxes, aliases, organisations, settings. It never
// reads mail.
//
// The tools cover mail and backups, without writing DNS records (OwnMail never changes DNS) and without
// starting a mailbox restore (backups.go says why).
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ownlabs-dev/ownmail/internal/control"
)

// Path is where the endpoint is mounted.
const Path = "/api/mcp"

// maxRequestBytes bounds one request; no tool takes more than a few
// kilobytes (an out-of-office text is at most 8 KB).
const maxRequestBytes = 1 << 20

const instructions = "OwnMail is a self-hosted mail server. These tools manage it: mail domains, " +
	"mailboxes (personal, shared, rooms and equipment), aliases and distribution groups, organisations " +
	"(groups of domains whose mailboxes can share with each other), out-of-office replies and forwarding " +
	"set for a mailbox, whether mailboxes may be used from AI programs, app passwords, the server's " +
	"settings, its health, the activity log and backups (their state, starting one, leaving a mailbox out). " +
	"They never read mail. " +
	"A domain receives mail once its MX record points to the mail server: get_mail_records lists every DNS " +
	"record to enter at the domain's DNS provider and checks them live. OwnMail never changes DNS itself; " +
	"tell the user what to enter. Passwords never pass through these tools: mailbox passwords and new app " +
	"passwords are set in the web interface. Destructive tools ask to repeat the name of what is deleted."

// call is what the authentication step hands to a tool.
type call struct {
	actor control.Actor
}

type callKey struct{}

func callFrom(ctx context.Context) (call, bool) {
	c, ok := ctx.Value(callKey{}).(call)
	return c, ok
}

// Handler serves MCP at Path. Only access tokens of admins
// (Authorization: Bearer oma_...) and tokens of programs connected with
// OAuth are accepted, never the session cookie, so a browser that is
// signed in to the administration cannot be made to use it.
func Handler(svc *control.Service, version string) http.Handler {
	srv := newServer(version)
	addMailTools(srv, svc)
	addMailTrafficTools(srv, svc)
	addMailQueueTools(srv, svc)
	addTLSReportTools(srv, svc)
	addDeliverabilityTools(srv, svc)
	addMailAccountTools(srv, svc)
	addSharingTools(srv, svc)
	addMailRulesTools(srv, svc)
	addMailAIAccessTools(srv, svc)
	addMailClientHostTools(srv, svc)
	addServerTools(srv, svc)
	addBackupTools(srv, svc)
	addUpdateTools(srv, svc)
	// Stateless: every request carries its own token, so there is no
	// session to remember or to take over.
	sdkHandler := sdk.NewStreamableHTTPHandler(
		func(*http.Request) *sdk.Server { return srv },
		&sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: maxRequestBytes,
			// The protection against DNS rebinding refuses requests that
			// reach a loopback listener with another Host, which is every
			// request through a reverse proxy on the same machine. A
			// rebinding page cannot send the access token, which every
			// request needs, so it gains nothing.
			DisableLocalhostProtection: true},
	)
	// Cross-origin protection refuses browsers' cross-site requests
	// (programs that are not browsers send no Origin).
	return http.NewCrossOriginProtection().Handler(headers(authenticate(svc, sdkHandler)))
}

func newServer(version string) *sdk.Server {
	return sdk.NewServer(&sdk.Implementation{Name: "ownmail", Title: "OwnMail", Version: version},
		&sdk.ServerOptions{Instructions: instructions})
}

func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// authenticate resolves the bearer token to an actor and puts it in the
// request context, where the SDK passes it on to the tool handlers: an
// access token (oma_…) or a token of a program connected with OAuth.
func authenticate(svc *control.Service, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		challenge := `Bearer realm="ownmail"`
		if m := svc.OAuthResourceMetadata(); m != "" {
			// Programs that sign in with OAuth find the authorization
			// server through the resource's metadata (RFC 9728).
			challenge += fmt.Sprintf(`, resource_metadata=%q`, m)
		}
		scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		token = strings.TrimSpace(token)
		if !strings.EqualFold(scheme, "Bearer") || token == "" {
			unauthorized(w, challenge, `send an access token as "Authorization: Bearer `+control.TokenPrefix+`..."; make one in the administration under Access tokens`)
			return
		}
		var actor control.Actor
		var err error
		if strings.HasPrefix(token, control.TokenPrefix) {
			actor, err = svc.TokenActor(r.Context(), token)
		} else {
			actor, err = svc.OAuthActor(r.Context(), token)
		}
		if err != nil {
			if control.KindOf(err) == control.Unauthenticated {
				unauthorized(w, challenge+`, error="invalid_token"`, "the access token is not valid")
				return
			}
			slog.Error("mcp: access token lookup failed", "err", err)
			writeJSONError(w, http.StatusInternalServerError, "something went wrong on the server")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), callKey{}, call{actor: actor})))
	})
}

func unauthorized(w http.ResponseWriter, challenge, msg string) {
	w.Header().Set("WWW-Authenticate", challenge)
	writeJSONError(w, http.StatusUnauthorized, msg)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
