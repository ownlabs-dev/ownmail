// Package jmap serves JMAP (RFC 8620, the core; RFC 8621, mail; RFC 8887's
// push over EventSource is part of the core) for the mailboxes: a modern
// protocol for mail programs and the basis of the own webmail.
//
// Accounts are the mailboxes a signed-in mailbox reaches as in IMAP: its
// own and those it has a grant on with the read right. The account id is
// the mailbox's storage id, never its address. Rights are read from the
// current directory on every request. Mail is the mail service's storage
// (package storage) directly: folders are Mailboxes, messages are Emails
// (in exactly one Mailbox: maxMailboxesPerEmail is 1), conversations are
// Threads. States come from the storage's change counters (mailstate.go),
// so changes made over IMAP, SMTP or the MCP endpoint are seen too.
//
// What a mail program writes is built by the server, as elsewhere: new
// Emails (Email/set create) go through client.Compose, never with header
// fields the program wrote itself; imported messages (Email/import) are
// stored as they are, like IMAP APPEND. Sending (EmailSubmission) goes
// through the submission pipeline like the submission port.
//
// Everything a request carries is untrusted: sizes, counts and nesting are
// bounded, messages are parsed with the same limits as elsewhere.
package jmap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/client"
	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/directory"
	"github.com/ownlabs-dev/ownmail/internal/mail/sched"
	"github.com/ownlabs-dev/ownmail/internal/mail/signin"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
	"github.com/ownlabs-dev/ownmail/internal/mail/submission"
	"github.com/ownlabs-dev/ownmail/internal/mail/web"
)

// Paths, below the web socket's root.
const (
	WellKnownPath  = "/.well-known/jmap"
	BasePath       = "/jmap/"
	sessionPath    = "/jmap/session"
	apiPath        = "/jmap/api"
	downloadPrefix = "/jmap/download/"
	uploadPrefix   = "/jmap/upload/"
	eventPath      = "/jmap/eventsource"
)

// Capabilities.
const (
	capCore     = "urn:ietf:params:jmap:core"
	capMail     = "urn:ietf:params:jmap:mail"
	capSubmit   = "urn:ietf:params:jmap:submission"
	capVacation = "urn:ietf:params:jmap:vacationresponse"
	// capContacts is in contacts.go, capCalendars in calendars.go.
)

// Limits.
const (
	maxSizeRequest     = 10 << 20
	maxCallsInRequest  = 32
	maxObjectsInGet    = 500
	maxObjectsInSet    = 500
	maxConcurrentReq   = 4
	maxConcurrentUp    = 4
	maxUploadBytes     = 50 << 20
	maxQueryLimit      = 1000
	maxBodyValueBytes  = 4 << 20
	defaultQueryLimit  = 256
	maxEventSources    = 8
	minPing            = 10 // seconds
	maxPing            = 600
	defaultSearchBytes = 512 << 20
	defaultSearchTime  = 20 * time.Second
)

// Backend is what the handler needs of the mail service (*server.Server).
type Backend interface {
	Directory() *directory.Directory
	Store() *storage.Store
	SignIn() *signin.Checker
	// Sender sends messages; nil means sending is not possible.
	Sender() *submission.Pipeline
	client.RulesBackend
}

// Options configure a Handler.
type Options struct {
	Backend Backend
	Logger  *slog.Logger
	// Now is the clock (tests); nil means time.Now.
	Now func() time.Time
	// SearchBytes and SearchTime bound the message text one query reads
	// (searching in bodies); 0 means the defaults.
	SearchBytes int64
	SearchTime  time.Duration
	// Authenticate, when set, signs in a request in other ways than with
	// HTTP Basic: the session of the mailbox area, for the mail program in
	// the browser (account.Handler.Grant, which checked it against the
	// directory already). ok false falls back to Basic.
	Authenticate func(r *http.Request) (signin.Grant, bool)
	// SessionCookie names the cookie of that session: a request that
	// carries it and no credentials is not asked for a password (the
	// browser would show its own sign-in prompt), it is refused.
	SessionCookie string
	// Calendars serves the calendars (*dav.Handler); nil offers none.
	Calendars CalendarBackend
}

// Handler serves JMAP.
type Handler struct {
	o     Options
	log   *slog.Logger
	blobs *uploads

	mu      sync.Mutex
	running map[string]int // storage id → requests in progress
	sources map[string]int // storage id → open event sources
	// stopping is closed when Run ends: open event sources end, so that the
	// web server can shut down without waiting for them.
	stopping chan struct{}
}

// New returns a handler.
func New(o Options) *Handler {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.SearchBytes == 0 {
		o.SearchBytes = defaultSearchBytes
	}
	if o.SearchTime == 0 {
		o.SearchTime = defaultSearchTime
	}
	return &Handler{o: o, log: o.Logger, blobs: newUploads(o.Backend.Store().TempDir(), o.Now),
		running: map[string]int{}, sources: map[string]int{}, stopping: make(chan struct{})}
}

// Run removes expired uploads until ctx ends.
func (h *Handler) Run(ctx context.Context) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			close(h.stopping)
			h.blobs.clear()
			return
		case <-t.C:
			h.blobs.expire()
		}
	}
}

// ServeHTTP routes the JMAP paths.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	hd := w.Header()
	hd.Set("Cache-Control", "no-store")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	p := r.URL.Path
	switch {
	case p == WellKnownPath && r.Method == http.MethodGet:
		http.Redirect(w, r, sessionPath, http.StatusTemporaryRedirect)
		return
	case p == WellKnownPath:
		methodNotAllowed(w, "GET")
		return
	}
	s, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	switch {
	case p == sessionPath:
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		writeJSON(w, http.StatusOK, h.sessionObject(r, s))
	case p == apiPath:
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		h.api(w, r, s)
	case strings.HasPrefix(p, downloadPrefix):
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, "GET, HEAD")
			return
		}
		h.download(w, r, s)
	case strings.HasPrefix(p, uploadPrefix):
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		h.upload(w, r, s)
	case strings.HasPrefix(p, viewPrefix):
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, "GET, HEAD")
			return
		}
		h.view(w, r, s)
	case p == eventPath:
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		h.eventSource(w, r, s)
	default:
		problem(w, http.StatusNotFound, "about:blank", "Not found.")
	}
}

func methodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	problem(w, http.StatusMethodNotAllowed, "about:blank", "This method is not supported here.")
}

// session is one signed-in request.
type session struct {
	g   signin.Grant
	dir *directory.Directory
	me  *config.Mailbox
	// client names the client in the Received field of what it sends.
	client string
}

// authenticate signs a request in; on failure it has answered.
func (h *Handler) authenticate(w http.ResponseWriter, r *http.Request) (*session, bool) {
	dir := h.o.Backend.Directory()
	var g signin.Grant
	ok := false
	if h.o.Authenticate != nil {
		g, ok = h.o.Authenticate(r)
	}
	bySession := ok
	if !ok {
		challenge := func() {
			if !h.fromBrowser(r) {
				w.Header().Set("WWW-Authenticate", `Basic realm="Mail", charset="UTF-8"`)
			}
			problem(w, http.StatusUnauthorized, "about:blank", "Sign in with your e-mail address and password.")
		}
		user, pass, has := basicAuth(r)
		if !has {
			challenge()
			return nil, false
		}
		ip, _ := web.ClientIP(r)
		var err error
		g, err = h.o.Backend.SignIn().Check(dir, ip, user, pass)
		switch {
		case errors.Is(err, signin.ErrThrottled):
			w.Header().Set("Retry-After", strconv.Itoa(int(signin.Window/time.Second)))
			problem(w, http.StatusTooManyRequests, "about:blank", "Too many failed sign-ins. Try again in 15 minutes.")
			return nil, false
		case err != nil:
			challenge()
			return nil, false
		}
	}
	me, found := dir.MailboxByStorageID(g.StorageID)
	// A session of the mailbox area was checked by the area; it may be
	// open while mail programs are held to app passwords.
	if !found || (!bySession && !signin.Valid(dir, g)) {
		if !h.fromBrowser(r) {
			w.Header().Set("WWW-Authenticate", `Basic realm="Mail", charset="UTF-8"`)
		}
		problem(w, http.StatusUnauthorized, "about:blank", "Sign in with your e-mail address and password.")
		return nil, false
	}
	client := "unknown"
	if ip, ok := web.ClientIP(r); ok {
		client = "[" + ip.String() + "]"
	}
	return &session{g: g, dir: dir, me: me, client: client}, true
}

// fromBrowser tells whether r comes from the mailbox area's page: it
// carries the area's session cookie (valid or not) and no credentials.
func (h *Handler) fromBrowser(r *http.Request) bool {
	if h.o.SessionCookie == "" || r.Header.Get("Authorization") != "" {
		return false
	}
	_, err := r.Cookie(h.o.SessionCookie)
	return err == nil
}

// basicAuth reads HTTP Basic credentials, bounded in size.
func basicAuth(r *http.Request) (user, pass string, ok bool) {
	v := r.Header.Get("Authorization")
	if len(v) > 4096 {
		return "", "", false
	}
	user, pass, ok = r.BasicAuth()
	return user, pass, ok && user != ""
}

// ---- the session resource ----

func baseURL(r *http.Request) string {
	proto := "https"
	if r.TLS == nil {
		if p := r.Header.Get("X-Forwarded-Proto"); p == "http" || p == "https" {
			proto = p
		} else if host, _, _ := strings.Cut(r.Host, ":"); host == "localhost" || host == "127.0.0.1" || host == "[::1]" {
			proto = "http"
		}
	}
	return proto + "://" + r.Host
}

func (h *Handler) sessionObject(r *http.Request, s *session) map[string]any {
	base := baseURL(r)
	accounts := map[string]any{}
	for _, a := range h.accounts(s) {
		accounts[a.id()] = map[string]any{
			"name":       a.box.Address,
			"isPersonal": a.own,
			"isReadOnly": !a.rights.Has(config.Write),
			"accountCapabilities": map[string]any{
				capMail: map[string]any{
					"maxMailboxesPerEmail":       1,
					"maxMailboxDepth":            nil,
					"maxSizeMailboxName":         255,
					"maxSizeAttachmentsPerEmail": client.MaxSendAttachmentBytes,
					"emailQuerySortOptions":      sortOptions,
					"mayCreateTopLevelMailbox":   a.rights.Has(config.Write),
				},
				capSubmit:   map[string]any{"maxDelayedSend": 0, "submissionExtensions": map[string]any{}},
				capVacation: map[string]any{},
				capContacts: map[string]any{"maxAddressBooksPerCard": 1, "mayCreateAddressBook": false},
			},
		}
		if h.o.Calendars != nil {
			accounts[a.id()].(map[string]any)["accountCapabilities"].(map[string]any)[capCalendars] = map[string]any{
				"maxCalendarsPerEvent": 1, "minDateTime": "1900-01-01T00:00:00Z", "maxDateTime": "2999-12-31T23:59:59Z",
				"maxExpandedQueryDuration": "P" + strconv.Itoa(maxExpandDays) + "D", "maxParticipantsPerEvent": sched.MaxAttendees,
				"mayCreateCalendar": a.own,
			}
		}
	}
	own := s.me.StorageID
	caps := map[string]any{
		capCore: map[string]any{
			"maxSizeUpload":         maxUploadBytes,
			"maxConcurrentUpload":   maxConcurrentUp,
			"maxSizeRequest":        maxSizeRequest,
			"maxConcurrentRequests": maxConcurrentReq,
			"maxCallsInRequest":     maxCallsInRequest,
			"maxObjectsInGet":       maxObjectsInGet,
			"maxObjectsInSet":       maxObjectsInSet,
			"collationAlgorithms":   []string{"i;ascii-casemap", "i;unicode-casemap"},
		},
		capMail:     map[string]any{},
		capSubmit:   map[string]any{},
		capVacation: map[string]any{},
		capContacts: map[string]any{},
	}
	primary := map[string]string{capMail: own, capSubmit: own, capVacation: own, capContacts: own}
	if h.o.Calendars != nil {
		caps[capCalendars] = map[string]any{}
		primary[capCalendars] = own
	}
	return map[string]any{
		"capabilities":    caps,
		"accounts":        accounts,
		"primaryAccounts": primary,
		"username":        s.me.Address,
		"apiUrl":          base + apiPath,
		"downloadUrl":     base + downloadPrefix + "{accountId}/{blobId}/{name}?type={type}",
		"uploadUrl":       base + uploadPrefix + "{accountId}/",
		"eventSourceUrl":  base + eventPath + "?types={types}&closeafter={closeafter}&ping={ping}",
		"state":           h.sessionState(s),
	}
}

// sessionState changes when the accounts or their rights change.
func (h *Handler) sessionState(s *session) string {
	var b strings.Builder
	for _, a := range h.accounts(s) {
		fmt.Fprintf(&b, "%s:%d;", a.box.StorageID, a.rights)
	}
	return hashState(b.String())
}

// ---- the API ----

type request struct {
	Using       []string          `json:"using"`
	MethodCalls []json.RawMessage `json:"methodCalls"`
	CreatedIDs  map[string]string `json:"createdIds"`
}

// invocation is one method call or response: [name, arguments, call id].
type invocation struct {
	Name string
	Args json.RawMessage
	ID   string
}

func (i invocation) MarshalJSON() ([]byte, error) {
	return json.Marshal([]any{i.Name, i.Args, i.ID})
}

// call is one method call being run.
type call struct {
	h       *Handler
	s       *session
	ctx     context.Context
	using   map[string]bool
	created map[string]string // creation id → id, for the whole request
	id      string
	out     []invocation
}

// methodError is a JMAP method-level error.
type methodError struct {
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
}

func (e *methodError) Error() string { return e.Type + ": " + e.Description }

func errInvalidArgs(format string, args ...any) error {
	return &methodError{Type: "invalidArguments", Description: fmt.Sprintf(format, args...)}
}

var (
	errAccountNotFound  = &methodError{Type: "accountNotFound"}
	errAccountReadOnly  = &methodError{Type: "accountReadOnly"}
	errCannotCalc       = &methodError{Type: "cannotCalculateChanges"}
	errUnknownMethod    = &methodError{Type: "unknownMethod"}
	errTooLarge         = &methodError{Type: "requestTooLarge"}
	errInvalidResultRef = &methodError{Type: "invalidResultReference"}
)

type method func(c *call, args json.RawMessage) (any, error)

// methods by name, with the capability they need.
var methods map[string]struct {
	capability string
	fn         method
}

func init() {
	methods = map[string]struct {
		capability string
		fn         method
	}{
		"Core/echo":                    {capCore, func(_ *call, a json.RawMessage) (any, error) { return a, nil }},
		"Mailbox/get":                  {capMail, mailboxGet},
		"Mailbox/changes":              {capMail, mailboxChanges},
		"Mailbox/query":                {capMail, mailboxQuery},
		"Mailbox/queryChanges":         {capMail, queryChangesUnsupported},
		"Mailbox/set":                  {capMail, mailboxSet},
		"Thread/get":                   {capMail, threadGet},
		"Thread/changes":               {capMail, threadChanges},
		"Email/get":                    {capMail, emailGet},
		"Email/changes":                {capMail, emailChanges},
		"Email/query":                  {capMail, emailQuery},
		"Email/queryChanges":           {capMail, queryChangesUnsupported},
		"Email/set":                    {capMail, emailSet},
		"Email/copy":                   {capMail, emailCopy},
		"Email/import":                 {capMail, emailImport},
		"Email/parse":                  {capMail, emailParse},
		"SearchSnippet/get":            {capMail, snippetGet},
		"Identity/get":                 {capSubmit, identityGet},
		"Identity/changes":             {capSubmit, identityChanges},
		"Identity/set":                 {capSubmit, identitySet},
		"EmailSubmission/get":          {capSubmit, submissionGet},
		"EmailSubmission/changes":      {capSubmit, submissionChanges},
		"EmailSubmission/query":        {capSubmit, submissionQuery},
		"EmailSubmission/queryChanges": {capSubmit, queryChangesUnsupported},
		"EmailSubmission/set":          {capSubmit, submissionSet},
		"AddressBook/get":              {capContacts, addressBookGet},
		"AddressBook/changes":          {capContacts, addressBookChanges},
		"AddressBook/set":              {capContacts, addressBookSet},
		"ContactCard/get":              {capContacts, contactCardGet},
		"ContactCard/changes":          {capContacts, contactCardChanges},
		"ContactCard/query":            {capContacts, contactCardQuery},
		"ContactCard/queryChanges":     {capContacts, queryChangesUnsupported},
		"ContactCard/set":              {capContacts, contactCardSet},
		"Calendar/get":                 {capCalendars, calendarGet},
		"Calendar/changes":             {capCalendars, calendarChanges},
		"Calendar/set":                 {capCalendars, calendarSet},
		"CalendarEvent/get":            {capCalendars, calendarEventGet},
		"CalendarEvent/changes":        {capCalendars, calendarEventChanges},
		"CalendarEvent/query":          {capCalendars, calendarEventQuery},
		"CalendarEvent/queryChanges":   {capCalendars, queryChangesUnsupported},
		"CalendarEvent/set":            {capCalendars, calendarEventSet},
		"ParticipantIdentity/get":      {capCalendars, participantIdentityGet},
		"ParticipantIdentity/changes":  {capCalendars, participantIdentityChanges},
		"ParticipantIdentity/set":      {capCalendars, participantIdentitySet},
		"VacationResponse/get":         {capVacation, vacationGet},
		"VacationResponse/set":         {capVacation, vacationSet},
	}
}

// api runs a JMAP request.
func (h *Handler) api(w http.ResponseWriter, r *http.Request, s *session) {
	if !h.acquire(s.me.StorageID) {
		w.Header().Set("Retry-After", "5")
		problem(w, http.StatusTooManyRequests, "urn:ietf:params:jmap:error:limit", "Too many requests at the same time.", "limit", "maxConcurrentRequests")
		return
	}
	defer h.release(s.me.StorageID)
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		problem(w, http.StatusBadRequest, "urn:ietf:params:jmap:error:notJSON", "The request must be JSON.")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxSizeRequest+1))
	if err != nil {
		problem(w, http.StatusBadRequest, "urn:ietf:params:jmap:error:notJSON", "The request could not be read.")
		return
	}
	if len(body) > maxSizeRequest {
		problem(w, http.StatusRequestEntityTooLarge, "urn:ietf:params:jmap:error:limit", "The request is too large.", "limit", "maxSizeRequest")
		return
	}
	var req request
	if err := json.Unmarshal(body, &req); err != nil {
		problem(w, http.StatusBadRequest, "urn:ietf:params:jmap:error:notJSON", "The request is not valid JSON.")
		return
	}
	if req.Using == nil || req.MethodCalls == nil {
		problem(w, http.StatusBadRequest, "urn:ietf:params:jmap:error:notRequest", "The request needs using and methodCalls.")
		return
	}
	using := map[string]bool{}
	for _, u := range req.Using {
		switch u {
		case capCore, capMail, capSubmit, capVacation, capContacts:
			using[u] = true
		case capCalendars:
			if h.o.Calendars == nil {
				problem(w, http.StatusBadRequest, "urn:ietf:params:jmap:error:unknownCapability", "The capability "+strconv.Quote(u)+" is not supported.")
				return
			}
			using[u] = true
		default:
			problem(w, http.StatusBadRequest, "urn:ietf:params:jmap:error:unknownCapability", "The capability "+strconv.Quote(cut(u, 100))+" is not supported.")
			return
		}
	}
	if len(req.MethodCalls) > maxCallsInRequest {
		problem(w, http.StatusBadRequest, "urn:ietf:params:jmap:error:limit", "Too many method calls in one request.", "limit", "maxCallsInRequest")
		return
	}
	calls := make([]invocation, 0, len(req.MethodCalls))
	for _, raw := range req.MethodCalls {
		var parts []json.RawMessage
		if err := json.Unmarshal(raw, &parts); err != nil || len(parts) != 3 {
			problem(w, http.StatusBadRequest, "urn:ietf:params:jmap:error:notRequest", "Every method call is [name, arguments, call id].")
			return
		}
		var inv invocation
		if json.Unmarshal(parts[0], &inv.Name) != nil || json.Unmarshal(parts[2], &inv.ID) != nil {
			problem(w, http.StatusBadRequest, "urn:ietf:params:jmap:error:notRequest", "Every method call is [name, arguments, call id].")
			return
		}
		inv.Args = parts[1]
		calls = append(calls, inv)
	}
	created := map[string]string{}
	for k, v := range req.CreatedIDs {
		created[k] = v
	}
	var responses []invocation
	for _, inv := range calls {
		c := &call{h: h, s: s, ctx: r.Context(), using: using, created: created, id: inv.ID}
		args, err := resolveRefs(inv.Args, responses)
		if err != nil {
			responses = append(responses, errorResponse(inv.ID, err))
			continue
		}
		m, ok := methods[inv.Name]
		if !ok {
			responses = append(responses, errorResponse(inv.ID, errUnknownMethod))
			continue
		}
		if !using[m.capability] {
			responses = append(responses, errorResponse(inv.ID, &methodError{Type: "unknownMethod",
				Description: "add " + m.capability + " to using"}))
			continue
		}
		res, err := m.fn(c, args)
		if err != nil {
			var me *methodError
			if !errors.As(err, &me) {
				if r.Context().Err() == nil {
					h.log.Error("jmap: method failed", "method", inv.Name, "err", err)
				}
				me = &methodError{Type: "serverFail", Description: "Something went wrong on the server."}
			}
			responses = append(responses, errorResponse(inv.ID, me))
			continue
		}
		b, err := json.Marshal(res)
		if err != nil {
			h.log.Error("jmap: encode response", "method", inv.Name, "err", err)
			responses = append(responses, errorResponse(inv.ID, &methodError{Type: "serverFail"}))
			continue
		}
		responses = append(responses, invocation{Name: inv.Name, Args: b, ID: inv.ID})
		responses = append(responses, c.out...)
	}
	resp := map[string]any{"methodResponses": responses, "sessionState": h.sessionState(s)}
	if req.CreatedIDs != nil {
		resp["createdIds"] = created
	}
	writeJSON(w, http.StatusOK, resp)
}

func errorResponse(id string, err error) invocation {
	var me *methodError
	if !errors.As(err, &me) {
		me = &methodError{Type: "serverFail"}
	}
	b, _ := json.Marshal(me)
	return invocation{Name: "error", Args: b, ID: id}
}

// acquire counts a request of a mailbox against maxConcurrentReq.
func (h *Handler) acquire(sid string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.running[sid] >= maxConcurrentReq {
		return false
	}
	h.running[sid]++
	return true
}

func (h *Handler) release(sid string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.running[sid]--; h.running[sid] <= 0 {
		delete(h.running, sid)
	}
}

// resolveRefs replaces arguments "#name": {resultOf, name, path} with the
// value the path points at in an earlier response.
func resolveRefs(args json.RawMessage, responses []invocation) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(args, &m); err != nil {
		return nil, errInvalidArgs("the arguments must be an object")
	}
	changed := false
	for k, v := range m {
		name, isRef := strings.CutPrefix(k, "#")
		if !isRef {
			continue
		}
		if _, both := m[name]; both {
			return nil, errInvalidArgs("both %s and #%s were given", name, name)
		}
		var ref struct {
			ResultOf string `json:"resultOf"`
			Name     string `json:"name"`
			Path     string `json:"path"`
		}
		if err := json.Unmarshal(v, &ref); err != nil {
			return nil, errInvalidResultRef
		}
		var found *invocation
		for i := range responses {
			if responses[i].ID == ref.ResultOf && responses[i].Name == ref.Name {
				found = &responses[i]
				break
			}
		}
		if found == nil {
			return nil, &methodError{Type: "invalidResultReference", Description: "no response " + ref.Name + " for " + ref.ResultOf}
		}
		var doc any
		if err := json.Unmarshal(found.Args, &doc); err != nil {
			return nil, errInvalidResultRef
		}
		val, err := pointer(doc, ref.Path)
		if err != nil {
			return nil, &methodError{Type: "invalidResultReference", Description: err.Error()}
		}
		b, err := json.Marshal(val)
		if err != nil {
			return nil, errInvalidResultRef
		}
		delete(m, k)
		m[name] = b
		changed = true
	}
	if !changed {
		return args, nil
	}
	return json.Marshal(m)
}

// pointer evaluates a JSON pointer with JMAP's "*" (RFC 8620, 3.7).
func pointer(doc any, path string) (any, error) {
	if path == "" {
		return doc, nil
	}
	if !strings.HasPrefix(path, "/") {
		return nil, errors.New("the path must start with /")
	}
	parts := strings.Split(path[1:], "/")
	return walkPointer(doc, parts)
}

func walkPointer(doc any, parts []string) (any, error) {
	if len(parts) == 0 {
		return doc, nil
	}
	p := strings.ReplaceAll(strings.ReplaceAll(parts[0], "~1", "/"), "~0", "~")
	switch d := doc.(type) {
	case map[string]any:
		v, ok := d[p]
		if !ok {
			return nil, fmt.Errorf("the path has no %q", p)
		}
		return walkPointer(v, parts[1:])
	case []any:
		if p == "*" {
			out := []any{}
			for _, e := range d {
				v, err := walkPointer(e, parts[1:])
				if err != nil {
					return nil, err
				}
				if l, ok := v.([]any); ok {
					out = append(out, l...)
				} else {
					out = append(out, v)
				}
			}
			return out, nil
		}
		i, err := strconv.Atoi(p)
		if err != nil || i < 0 || i >= len(d) {
			return nil, fmt.Errorf("the path has no index %q", p)
		}
		return walkPointer(d[i], parts[1:])
	}
	return nil, fmt.Errorf("the path goes past a value at %q", p)
}

// ---- helpers ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
}

// problem answers with an RFC 7807 problem (JMAP request-level errors);
// extra are key, value pairs.
func problem(w http.ResponseWriter, status int, typ, detail string, extra ...string) {
	body := map[string]any{"type": typ, "status": status, "detail": detail}
	for i := 0; i+1 < len(extra); i += 2 {
		body[extra[i]] = extra[i+1]
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// validID tells whether s is a JMAP Id (RFC 8620, 1.2).
func validID(s string) bool {
	if s == "" || len(s) > 255 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// query values of a URL, bounded.
func queryValue(u *url.URL, key string) string {
	v := u.Query().Get(key)
	if len(v) > 1024 {
		return ""
	}
	return v
}
