package config

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Admin socket endpoints (see Client for their use):
//
//	POST   /load                            body Config; 204, or 400 with an error text
//	GET    /status                          Status
//	GET    /events?after=<id>               []Event, oldest first, at most 500
//	POST   /mailboxes/{storage_id}/unblock  204, 404 if unknown
//	DELETE /mailboxes/{storage_id}          204 (also when there was no data), 409 while configured
//	POST   /checks/outbound                 OutboundCheck
//	POST   /checks/relay                    body Relay → RelayCheck (connects and signs in; sends nothing)
//	POST   /send                            body OutgoingMail; 204 once the message is stored or queued, 400 with an error text
//	GET    /traffic                         []TrafficHour of the last 8 days with any counts, oldest first
//	GET    /tls-reports?since=<RFC 3339>    []TLSReport received since then (kept TLSReportKeep), oldest first
//	POST   /checks/listed                   body ListedRequest → []ListedResult (the addresses in the sender blocklists)
//	GET    /check-replies?domain=<domain>   []CheckReply to CheckReplyPrefix addresses of the domain, newest first
//
// The archive of a domain (#41; 404 for an unknown archived message):
//
//	GET    /archive?domain=&q=&after=&before=&cursor=   ArchiveResult, newest first (after, before: RFC 3339)
//	GET    /archive/message?domain=&id=                 message/rfc822
//	GET    /archive/export?domain=&q=&after=&before=    application/zip of the matching messages, streamed
//
// Import and export of a mailbox (the mailbox must be configured, else
// 404; see "Import and export" in docs/Architecture.md):
//
//	POST   /mailboxes/{sid}/imports/check         body ImportSource → ImportCheck
//	POST   /mailboxes/{sid}/imports               body ImportStart → ImportJob (waiting)
//	POST   /mailboxes/{sid}/uploads               body UploadRequest → ImportJob (uploading)
//	PUT    /mailboxes/{sid}/uploads/{id}?offset=N body: the bytes → UploadProgress
//	POST   /mailboxes/{sid}/imports/{id}/start    body ImportResume → ImportJob (waiting)
//	GET    /mailboxes/{sid}/imports               []ImportJob, newest first, without failures
//	GET    /mailboxes/{sid}/imports/{id}          ImportJob with Failures
//	DELETE /mailboxes/{sid}/imports/{id}          204: cancels an unfinished job, removes a finished one
//	GET    /mailboxes/{sid}/export                application/zip, streamed
//
// {id} is the job's ImportJob.ID, an opaque string (see ValidImportID);
// one that does not have that form is an unknown job (404).
//
// Answers that are not a success carry a plain-text reason meant for
// people (never a password): 400 invalid input, 404 unknown mailbox or job,
// 409 not possible in the job's state, another import of the mailbox not
// finished yet, or an export of it running, 413 over MaxImportBytes or
// MaxUploadPart, 429 more than ImportRateLimit checks and starts per
// mailbox and hour or more than MaxExports exports at once, 502 the other
// server failed (connection, certificate, sign-in, its answer), 507 not
// enough disk space.
//
// DELETE /mailboxes/{sid} cancels the mailbox's import jobs and waits for
// them before deleting its data.
const (
	PathLoad       = "/load"
	PathStatus     = "/status"
	PathEvents     = "/events"
	PathMailbox    = "/mailboxes/"
	PathOutbound   = "/checks/outbound"
	PathRelay      = "/checks/relay"
	PathSend       = "/send"
	PathTraffic    = "/traffic"
	PathTLSReports = "/tls-reports"
	PathListed     = "/checks/listed"
	PathReplies    = "/check-replies"
	PathArchive    = "/archive"
	PathArchiveMsg = "/archive/message"
	PathArchiveZip = "/archive/export"

	// Below PathMailbox + storage id.
	PathImports      = "/imports"
	PathImportsCheck = "/imports/check"
	PathUploads      = "/uploads"
	PathExport       = "/export"
)

// Limits of import and export (the service enforces them; the panel may
// check them earlier for a better message).
const (
	// MaxImportBytes is the largest file that can be uploaded for import.
	MaxImportBytes = 20 << 30
	// MaxUploadPart is the largest part of an upload sent in one PUT.
	MaxUploadPart = 256 << 20
	// ImportRateLimit is how many checks and starts (also uploads and
	// continuing a job) a mailbox may have per hour.
	ImportRateLimit = 10
	// MaxImportFailures is how many failed or skipped messages a job lists.
	MaxImportFailures = 1000
	// ImportRetention is how long finished jobs are kept.
	ImportRetention = 30 * 24 * time.Hour
	// MaxExports is how many exports run at once in the service (one per
	// mailbox).
	MaxExports = 4
	// StreamIdleTimeout ends an upload or export on the admin socket when no
	// byte moved for this long.
	StreamIdleTimeout = 2 * time.Minute
)

// Import job kinds.
const (
	ImportIMAP = "imap"
	ImportFile = "file"
)

// Import job states. A job goes uploading → checking → ready (file) or
// starts waiting (IMAP), then waiting → running → done, failed or
// cancelled. A running IMAP job becomes paused when the other server
// limits downloads (Gmail) and interrupted when the service restarted;
// both continue with ImportResume and the password. A file job continues
// by itself after a restart.
const (
	ImportUploading   = "uploading"
	ImportChecking    = "checking"
	ImportReady       = "ready"
	ImportWaiting     = "waiting"
	ImportRunning     = "running"
	ImportPaused      = "paused"
	ImportDone        = "done"
	ImportFailed      = "failed"
	ImportCancelled   = "cancelled"
	ImportInterrupted = "interrupted"
)

// ImportFinished tells whether a job in state s has ended for good.
func ImportFinished(s string) bool {
	return s == ImportDone || s == ImportFailed || s == ImportCancelled
}

// ImportSource is another mail account to import from over IMAP. It is
// only ever sent to the service, never answered: the password is used
// for this check or job and kept in memory only. String and LogValue hide
// the password, so the value can be logged by mistake without harm.
type ImportSource struct {
	// Host is a host name or IP address.
	Host string `json:"host"`
	// Port is 993 (TLS) or 143 (STARTTLS required).
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s ImportSource) String() string {
	return fmt.Sprintf("%s@%s:%d", s.Username, s.Host, s.Port)
}

// GoString keeps %#v from printing the password.
func (s ImportSource) GoString() string { return "config.ImportSource{" + s.String() + "}" }

// LogValue keeps log/slog from printing the password.
func (s ImportSource) LogValue() slog.Value {
	return slog.GroupValue(slog.String("host", s.Host), slog.Int("port", s.Port), slog.String("username", s.Username))
}

// ImportChoices say what a job copies.
type ImportChoices struct {
	// Folders are the source folders to copy (ImportFolder.Remote). Nil
	// means those selected by default (ImportFolder.Selected), plus junk
	// and trash folders as IncludeJunk and IncludeTrash say. When set,
	// exactly these folders are copied and the two flags are ignored;
	// unknown names are refused (400).
	Folders      []string `json:"folders,omitempty"`
	IncludeJunk  bool     `json:"include_junk,omitempty"`
	IncludeTrash bool     `json:"include_trash,omitempty"`
}

// ImportStart starts an IMAP import.
type ImportStart struct {
	Source  ImportSource  `json:"source"`
	Choices ImportChoices `json:"choices"`
}

// ImportResume starts a file job that is ready (Choices used, Password
// ignored) or continues a paused or interrupted IMAP job (Password
// required, Choices ignored: the job keeps its own).
type ImportResume struct {
	Choices  ImportChoices `json:"choices"`
	Password string        `json:"password,omitempty"`
}

func (r ImportResume) String() string { return fmt.Sprintf("{%+v}", r.Choices) }

// GoString keeps %#v from printing the password.
func (r ImportResume) GoString() string { return "config.ImportResume" + r.String() }

// LogValue keeps log/slog from printing the password.
func (r ImportResume) LogValue() slog.Value { return slog.StringValue(r.String()) }

// UploadRequest declares a file upload for import.
type UploadRequest struct {
	// Name is the file name as the person chose it (shown, and used to
	// recognise Google Takeout); at most 255 bytes.
	Name string `json:"name"`
	// Size is the exact size in bytes, at most MaxImportBytes.
	Size int64 `json:"size"`
}

// UploadProgress is how many bytes of an upload the service has stored.
type UploadProgress struct {
	Received int64 `json:"received"`
}

// Notes on a source folder (ImportFolder.Note).
const (
	ImportNoteJunk      = "junk"      // not selected by default
	ImportNoteTrash     = "trash"     // not selected by default
	ImportNoteStarred   = "starred"   // Gmail: repeats other folders, not selected
	ImportNoteImportant = "important" // Gmail: repeats other folders, not selected
	ImportNoteAllMail   = "all-mail"  // Gmail: copied last into Archive, without what is there already
	ImportNoteTooMany   = "too-many"  // over the limit of folders or depth: not copied
)

// ImportFolder is one source folder in an ImportCheck.
type ImportFolder struct {
	// Remote is the folder name at the source (the name in the file for
	// file imports), as ImportChoices.Folders refers to it.
	Remote string `json:"remote"`
	// Local is the folder it is copied into here; existing folders are
	// merged into.
	Local string `json:"local"`
	// SpecialUse is the special use of the local folder (e.g. "\Sent"),
	// or "".
	SpecialUse string `json:"special_use,omitempty"`
	Messages   int    `json:"messages"`
	Bytes      int64  `json:"bytes"`
	// Selected tells whether the folder is copied by default.
	Selected bool   `json:"selected"`
	Note     string `json:"note,omitempty"`
}

// ImportCheck is what a source holds and whether it fits.
type ImportCheck struct {
	Folders []ImportFolder `json:"folders"`
	// Messages and Bytes count the folders selected by default.
	Messages int   `json:"messages"`
	Bytes    int64 `json:"bytes"`
	// QuotaBytes is the mailbox's quota (0: no limit), UsedBytes what it
	// stores, QuotaLeft what is left (-1: no limit).
	QuotaBytes int64 `json:"quota_bytes"`
	UsedBytes  int64 `json:"used_bytes"`
	QuotaLeft  int64 `json:"quota_left"`
	// SkippedEntries counts entries of an uploaded file that are not mail
	// or were refused (unsafe names, nested archives, too large).
	SkippedEntries int `json:"skipped_entries,omitempty"`
	// OwnExport is set when an uploaded file is a "Download all mail" zip
	// of this panel: it was cleaned up once already, so the interface
	// suggests including Junk and Trash.
	OwnExport bool `json:"own_export,omitempty"`
}

// ImportFolderProgress is the mapping of one source folder and what was
// copied from it.
type ImportFolderProgress struct {
	Remote  string `json:"remote"`
	Local   string `json:"local"`
	Copied  int    `json:"copied"`
	Skipped int    `json:"skipped"`
	Failed  int    `json:"failed"`
	// Done is set once the folder was read to the end.
	Done bool `json:"done,omitempty"`
}

// ImportFailure is a message that was not copied.
type ImportFailure struct {
	Folder  string    `json:"folder"`
	Date    time.Time `json:"date,omitzero"`
	Subject string    `json:"subject,omitempty"` // shortened
	Reason  string    `json:"reason"`
}

// ImportJob is an import into a mailbox. It never holds a password.
type ImportJob struct {
	ID        string `json:"id"` // opaque, see ValidImportID
	StorageID string `json:"storage_id"`
	Kind      string `json:"kind"` // ImportIMAP or ImportFile
	State     string `json:"state"`
	// Error says why a job failed or paused (plain text, one line).
	Error string `json:"error,omitempty"`

	// IMAP source.
	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"`
	Username string `json:"username,omitempty"`

	// File source: name, declared size and bytes received so far.
	FileName string `json:"file_name,omitempty"`
	FileSize int64  `json:"file_size,omitempty"`
	Received int64  `json:"received,omitempty"`
	// Check is the overview of a file once it was scanned.
	Check *ImportCheck `json:"check,omitempty"`

	Choices ImportChoices `json:"choices"`
	// Folders maps the source folders being copied to ours, in the order
	// they are copied, with progress.
	Folders []ImportFolderProgress `json:"folders"`
	// Messages is how many messages the job will look at (known once it
	// runs); Copied, Skipped (already there) and Failed how it went;
	// Bytes is what was copied.
	Messages int   `json:"messages"`
	Copied   int   `json:"copied"`
	Skipped  int   `json:"skipped"`
	Failed   int   `json:"failed"`
	Bytes    int64 `json:"bytes"`

	Created  time.Time `json:"created"`
	Started  time.Time `json:"started,omitzero"`
	Finished time.Time `json:"finished,omitzero"`

	// Failures lists messages not copied (at most MaxImportFailures);
	// only GET /mailboxes/{sid}/imports/{id} fills it.
	Failures []ImportFailure `json:"failures,omitempty"`

	// Position is internal to the service (how far a file job got).
	Position int64 `json:"-"`
	// Scans is internal to the service: how often the scan of an upload
	// started without coming to an end.
	Scans int `json:"-"`
}

// OutgoingMail is a message the panel itself sends (password reset links,
// notices to admins and the like). The service writes the message, signs
// it for the domain of From and delivers or queues it. From must be a
// plain address in a configured domain or at the mail host's name (then it
// is not signed; the mail host's SPF record covers it); bounces are
// dropped, so it is typically a no-reply address. Text is required; HTML, when set, is sent as an alternative.
type OutgoingMail struct {
	From     string `json:"from"`
	FromName string `json:"from_name,omitempty"`
	To       string `json:"to"`
	Subject  string `json:"subject"`
	Text     string `json:"text"`
	HTML     string `json:"html,omitempty"`
}

// Status is what the service reports about itself.
type Status struct {
	// ConfigHash is Config.Hash of the loaded configuration ("" if none).
	ConfigHash string `json:"config_hash"`
	// Listeners tells per listener ("smtp", "submission", "submissions",
	// "imaps") whether it is listening, and the error if it could not.
	Listeners []Listener `json:"listeners"`
	// Web is the state of the web socket (the self-service area on the
	// mail host); nil when the service runs without one. The service runs
	// on when it cannot be set up; Error says why.
	Web *Listener `json:"web,omitempty"`
	// CertificateExpires is when the first certificate expires (zero if none).
	CertificateExpires time.Time `json:"certificate_expires"`
	// QueueLength is the number of messages waiting to be delivered.
	QueueLength int `json:"queue_length"`
	// QueueOldest is when the oldest message still waiting was queued;
	// zero when nothing waits (or by a service from before it was
	// reported).
	QueueOldest time.Time `json:"queue_oldest,omitzero"`
	// DiskFreeBytes is the free space where the service keeps mail; nil
	// when it could not be measured (or by a service from before it was
	// reported). Below DiskMinFreeBytes the service refuses new mail.
	DiskFreeBytes    *int64 `json:"disk_free_bytes,omitempty"`
	DiskMinFreeBytes int64  `json:"disk_min_free_bytes,omitempty"`
	// Mailboxes reports usage and block state of every configured mailbox.
	Mailboxes []MailboxStatus `json:"mailboxes"`
	// Orphans are storage ids that have data but are not configured.
	Orphans []string `json:"orphans"`
	// Kinds are the mailbox kinds the service knows (Kinds); a service
	// that reports none knows personal and shared only. The panel offers
	// a kind only once it is listed, since a service leaves a mailbox of a
	// kind it does not know out of its configuration.
	Kinds []string `json:"kinds,omitempty"`
}

// TrafficHour are the mail counts of one hour (UTC), starting at At. Only
// numbers: no addresses, senders or content.
type TrafficHour struct {
	At time.Time `json:"at"`
	// Received: messages from other servers accepted, once per message.
	Received int64 `json:"received"`
	// Junk: received messages judged as junk (part of Received).
	Junk int64 `json:"junk"`
	// Rejected: recipients and messages refused for good.
	Rejected int64 `json:"rejected"`
	// Greylisted: first attempts asked to come back later; not part of
	// Rejected, since most senders retry.
	Greylisted int64 `json:"greylisted"`
	// Sent: recipients delivered to other servers.
	Sent int64 `json:"sent"`
	// Bounced: recipients given up on.
	Bounced int64 `json:"bounced"`
	// Submitted: messages accepted from mail programs and the web.
	Submitted int64 `json:"submitted"`
}

// TLS reports (RFC 8460): other servers report how their attempts to
// deliver encrypted to a domain went. A domain asks for them with the
// record _smtp._tls.<domain> pointing to TLSReportLocal@<host name>; the
// service accepts reports at that address (no mailbox) and keeps those
// about its own domains for TLSReportKeep. One TLSReport is one policy
// of one report.
const (
	TLSReportLocal = "tls-reports"
	TLSReportKeep  = 100 * 24 * time.Hour
	// TLSReportMaxFailures bounds the failure details kept per report.
	TLSReportMaxFailures = 20
)

// Deliverability check (#20): the panel sends a message from
// CheckReplyPrefix<token>@<domain> to a checking service that answers
// automatically with how SPF, DKIM and DMARC came out there. The service
// accepts mail to such an address of its domains (no mailbox needed; the
// address wins over a catch-all) and keeps what the answer says for
// CheckReplyKeep, at most CheckReplyMax per domain.
const (
	CheckReplyPrefix = "ownmail-check-"
	// CheckTokenLen is the length of the token: lowercase hex.
	CheckTokenLen  = 32
	CheckReplyKeep = 30 * 24 * time.Hour
	CheckReplyMax  = 20
	// CheckReplyMaxText bounds the text of an answer kept.
	CheckReplyMaxText = 16 << 10
	// CheckReplyMaxChecks bounds the results kept per answer.
	CheckReplyMaxChecks = 20
)

// CheckToken returns the token of a check address's local part, or "".
func CheckToken(local string) string {
	if len(local) != len(CheckReplyPrefix)+CheckTokenLen || local[:len(CheckReplyPrefix)] != CheckReplyPrefix {
		return ""
	}
	t := local[len(CheckReplyPrefix):]
	for _, c := range t {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return ""
		}
	}
	return t
}

// CheckReply is the answer of a checking service to a test message.
type CheckReply struct {
	Token    string    `json:"token"`
	Domain   string    `json:"domain"`
	Received time.Time `json:"received"`
	// From is the answer's sender address.
	From string `json:"from"`
	// Checks are the results the answer lists, in its order, e.g.
	// {"spf", "pass"}; names and results lowercase.
	Checks []CheckResult `json:"checks"`
	// Text is the answer's text, cut to CheckReplyMaxText.
	Text string `json:"text"`
}

// CheckResult is one result of a CheckReply.
type CheckResult struct {
	Name   string `json:"name"`
	Result string `json:"result"`
}

// SenderBlocklists are looked up for POST /checks/listed besides the
// Spamhaus zones of Filter.Blocklists (zen.spamhaus.org without any):
// lists receivers commonly refuse mail from.
var SenderBlocklists = []string{"bl.spamcop.net", "psbl.surriel.com", "bl.mailspike.net"}

// MaxListedAddresses bounds the addresses of one ListedRequest.
const MaxListedAddresses = 8

// ListedRequest asks whether the server's public addresses are listed.
type ListedRequest struct {
	Addresses []string `json:"addresses"`
}

// ListedResult is one address in one blocklist.
type ListedResult struct {
	Address string `json:"address"`
	// Zone is masked (MaskZone).
	Zone string `json:"zone"`
	// State is "listed", "clean", "refused" (the list did not answer this
	// server's queries), "unknown" (the lookup failed) or "skipped" (the
	// list has no entries for IPv6 addresses).
	State string `json:"state"`
	// Codes are the answers of a listing, e.g. "127.0.0.2".
	Codes []string `json:"codes,omitempty"`
}

// States of a ListedResult.
const (
	ListedYes     = "listed"
	ListedNo      = "clean"
	ListedRefused = "refused"
	ListedUnknown = "unknown"
	ListedSkipped = "skipped"
)

// TLSReport is what one sending organisation reported about one domain
// for one period.
type TLSReport struct {
	// ID is unique per organisation, report and policy; a report sent
	// twice replaces the first.
	ID       string    `json:"id"`
	Received time.Time `json:"received"`
	// Org is the reporting organisation as it names itself.
	Org      string    `json:"org"`
	ReportID string    `json:"report_id"`
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	// Domain is the policy's domain (one of ours); PolicyType "sts",
	// "tlsa" or "no-policy-found".
	Domain     string `json:"domain"`
	PolicyType string `json:"policy_type"`
	// Success and Failure count connections (sessions).
	Success  int64              `json:"success"`
	Failure  int64              `json:"failure"`
	Failures []TLSReportFailure `json:"failures,omitempty"`
}

// TLSReportFailure is one kind of failure (RFC 8460 section 4.3) at one
// receiving host.
type TLSReportFailure struct {
	// Result is the result type, e.g. "certificate-expired".
	Result string `json:"result"`
	// MX is the receiving host the sender tried; SendingIP where from.
	MX        string `json:"mx,omitempty"`
	SendingIP string `json:"sending_ip,omitempty"`
	Count     int64  `json:"count"`
}

// Listener is the state of one port.
type Listener struct {
	Name      string `json:"name"`
	Address   string `json:"address"`
	Listening bool   `json:"listening"`
	Error     string `json:"error,omitempty"`
}

// ListenerDisabled is the Error of a port that was turned off on purpose
// (its address is "").
const ListenerDisabled = "disabled"

// MailboxStatus is what the service knows about one mailbox.
type MailboxStatus struct {
	StorageID string `json:"storage_id"`
	UsedBytes int64  `json:"used_bytes"`
	Messages  int    `json:"messages"`
	// Blocked is set when the service stopped the mailbox from sending.
	Blocked       bool      `json:"blocked"`
	BlockedReason string    `json:"blocked_reason,omitempty"`
	BlockedAt     time.Time `json:"blocked_at,omitzero"`
	// OutOfOffice: an out-of-office reply is on now (the text is not
	// reported).
	OutOfOffice bool `json:"out_of_office,omitempty"`
	// TwoFactor: the mailbox signs in to the mailbox area with a code
	// from an authenticator app as well (mail programs are not affected).
	TwoFactor bool `json:"two_factor,omitempty"`
}

// Event kinds.
const (
	EventBlocked        = "mailbox.blocked"
	EventSignInFailures = "mailbox.sign-in-failures"
	EventBounced        = "delivery.bounced"
	// EventSendLimit: a mailbox or domain reached a sending limit (at most
	// one event per mailbox and kind of limit per hour).
	EventSendLimit      = "mailbox.send-limit"
	EventListenerFailed = "listener.failed"
	// EventBlocklistRefused: a DNS blocklist refused to answer this
	// server's queries (answers in 127.255.255.0/24, typical through public
	// resolvers); at most one event per blocklist and day. Mail health
	// shows it.
	EventBlocklistRefused = "blocklist.refused"
	// EventNotForwarded: a message was delivered (or accepted) but not
	// forwarded to an outside address: it was judged Junk, or the domain
	// reached its sending limit.
	EventNotForwarded = "delivery.not-forwarded"
	// Import jobs that ended or stopped (StorageID set; Detail names the
	// job id, the source host and user or file name, and the counts, never
	// the password).
	EventImportFinished    = "import.finished"
	EventImportFailed      = "import.failed"
	EventImportPaused      = "import.paused"
	EventImportInterrupted = "import.interrupted"
	// EventTwoFactorOn and EventTwoFactorOff: the mailbox turned its
	// two-factor sign-in to the mailbox area on or off (StorageID set; no
	// secret in Detail). EventBackupCodes: it made new backup codes.
	EventTwoFactorOn  = "mailbox.two-factor-on"
	EventTwoFactorOff = "mailbox.two-factor-off"
	EventBackupCodes  = "mailbox.backup-codes"
)

// Event is something the panel should record in its activity log. Detail is
// plain text without secrets.
type Event struct {
	ID        int64     `json:"id"`
	At        time.Time `json:"at"`
	Kind      string    `json:"kind"`
	StorageID string    `json:"storage_id,omitempty"`
	Address   string    `json:"address,omitempty"`
	Detail    string    `json:"detail"`
	// Account is set for the account events (EventPasswordChanged …
	// EventAppPasswordUsed). It may hold a password hash or a MAC: the
	// panel records it in its database, never in the activity log.
	Account *AccountChange `json:"account,omitempty"`
}

// OutboundCheck is the result of trying to reach port 25 of another server.
type OutboundCheck struct {
	OK     bool   `json:"ok"`
	Target string `json:"target"`
	Error  string `json:"error,omitempty"`
}

// ParseDKIMKey parses a PEM PKCS#8 (or PKCS#1) RSA private key of at least
// 1024 bits.
func ParseDKIMKey(p string) (crypto.Signer, error) {
	block, _ := pem.Decode([]byte(p))
	if block == nil {
		return nil, errors.New("no PEM block")
	}
	var key any
	var err error
	switch block.Type {
	case "PRIVATE KEY":
		key, err = x509.ParsePKCS8PrivateKey(block.Bytes)
	case "RSA PRIVATE KEY":
		key, err = x509.ParsePKCS1PrivateKey(block.Bytes)
	default:
		return nil, fmt.Errorf("unexpected PEM type %q", block.Type)
	}
	if err != nil {
		return nil, err
	}
	k, ok := key.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("not an RSA key")
	}
	if k.N.BitLen() < 1024 {
		return nil, errors.New("RSA key too short")
	}
	return k, nil
}

// Client talks to the mail service's admin socket.
type Client struct {
	http *http.Client
	// stream carries uploads, exports and IMAP checks: no overall
	// timeout (they may take long), the request's context ends them, and
	// a connection on which no byte moved for StreamIdleTimeout fails.
	stream *http.Client
}

// NewClient returns a client for the Unix socket at path.
func NewClient(path string) *Client {
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", path)
	}
	return &Client{
		http: &http.Client{
			Timeout:   30 * time.Second,
			Transport: &http.Transport{Proxy: nil, DialContext: dial},
		},
		stream: &http.Client{
			Transport: &http.Transport{
				Proxy: nil,
				DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
					c, err := dial(ctx, network, addr)
					if err != nil {
						return nil, err
					}
					return &IdleConn{Conn: c, Timeout: StreamIdleTimeout}, nil
				},
				// Streams are rare; idle connections are not kept.
				DisableKeepAlives: true,
			},
		},
	}
}

// IdleConn is a connection whose deadline moves forward before every
// read and write: it fails only when no byte moved for Timeout.
type IdleConn struct {
	net.Conn
	Timeout time.Duration
}

func (c *IdleConn) Read(b []byte) (int, error) {
	c.Conn.SetReadDeadline(time.Now().Add(c.Timeout))
	return c.Conn.Read(b)
}

func (c *IdleConn) Write(b []byte) (int, error) {
	c.Conn.SetWriteDeadline(time.Now().Add(c.Timeout))
	return c.Conn.Write(b)
}

// base is ignored for Unix sockets except as the Host header.
const base = "http://ownmail-mail"

// Error is an answer of the service that is not a success.
type Error struct {
	Status int
	Msg    string
}

func (e *Error) Error() string {
	return fmt.Sprintf("mail service: %s (%d)", e.Msg, e.Status)
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	return c.doWith(ctx, c.http, method, path, body, out)
}

func (c *Client) doWith(ctx context.Context, hc *http.Client, method, path string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, r)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return decodeAnswer(resp, out)
}

func decodeAnswer(resp *http.Response, out any) error {
	if resp.StatusCode/100 != 2 {
		return answerError(resp)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(out)
}

func answerError(resp *http.Response) error {
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return &Error{Status: resp.StatusCode, Msg: string(bytes.TrimSpace(msg))}
}

// Load replaces the service's configuration.
func (c *Client) Load(ctx context.Context, cfg *Config) error {
	return c.do(ctx, http.MethodPost, PathLoad, cfg, nil)
}

// Status asks the service how it is.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var s Status
	err := c.do(ctx, http.MethodGet, PathStatus, nil, &s)
	return s, err
}

// Traffic returns the hourly mail counts the service keeps (8 days).
func (c *Client) Traffic(ctx context.Context) ([]TrafficHour, error) {
	var t []TrafficHour
	err := c.do(ctx, http.MethodGet, PathTraffic, nil, &t)
	return t, err
}

// TLSReports returns the TLS reports received since then.
func (c *Client) TLSReports(ctx context.Context, since time.Time) ([]TLSReport, error) {
	var r []TLSReport
	err := c.do(ctx, http.MethodGet, PathTLSReports+"?since="+url.QueryEscape(since.UTC().Format(time.RFC3339)), nil, &r)
	return r, err
}

// Events returns events with an id greater than after.
func (c *Client) Events(ctx context.Context, after int64) ([]Event, error) {
	var ev []Event
	err := c.do(ctx, http.MethodGet, PathEvents+"?after="+strconv.FormatInt(after, 10), nil, &ev)
	return ev, err
}

// Unblock lets a blocked mailbox send again.
func (c *Client) Unblock(ctx context.Context, storageID string) error {
	if !ValidStorageID(storageID) {
		return errors.New("invalid storage id")
	}
	return c.do(ctx, http.MethodPost, PathMailbox+url.PathEscape(storageID)+"/unblock", nil, nil)
}

// DeleteMailbox removes all data of a mailbox that is no longer in the
// loaded configuration (409 otherwise).
func (c *Client) DeleteMailbox(ctx context.Context, storageID string) error {
	if !ValidStorageID(storageID) {
		return errors.New("invalid storage id")
	}
	return c.do(ctx, http.MethodDelete, PathMailbox+url.PathEscape(storageID), nil, nil)
}

// Send hands a message to the service. An *Error with status 400 carries
// the reason the service refused it (for example an unknown recipient).
func (c *Client) Send(ctx context.Context, m OutgoingMail) error {
	return c.do(ctx, http.MethodPost, PathSend, m, nil)
}

// CheckOutbound asks the service to try a connection to port 25 elsewhere.
// RelayCheck is the result of connecting and signing in to a relay.
type RelayCheck struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// CheckRelay connects to r and signs in as delivery would; nothing is
// sent. r holds a password: the request goes only over the admin socket.
func (c *Client) CheckRelay(ctx context.Context, r Relay) (RelayCheck, error) {
	var out RelayCheck
	err := c.do(ctx, http.MethodPost, PathRelay, r, &out)
	return out, err
}

// CheckListed looks the addresses up in the sender blocklists.
func (c *Client) CheckListed(ctx context.Context, addresses []string) ([]ListedResult, error) {
	var out []ListedResult
	err := c.do(ctx, http.MethodPost, PathListed, ListedRequest{Addresses: addresses}, &out)
	return out, err
}

// CheckReplies returns the answers to test messages of a domain, newest first.
func (c *Client) CheckReplies(ctx context.Context, domain string) ([]CheckReply, error) {
	var out []CheckReply
	err := c.do(ctx, http.MethodGet, PathReplies+"?domain="+url.QueryEscape(domain), nil, &out)
	return out, err
}

func (c *Client) CheckOutbound(ctx context.Context) (OutboundCheck, error) {
	var r OutboundCheck
	err := c.do(ctx, http.MethodPost, PathOutbound, nil, &r)
	return r, err
}

func mailboxPath(storageID string) (string, error) {
	if !ValidStorageID(storageID) {
		return "", errors.New("invalid storage id")
	}
	return PathMailbox + url.PathEscape(storageID), nil
}

func jobPath(storageID, id, under string) (string, error) {
	p, err := mailboxPath(storageID)
	if err != nil {
		return "", err
	}
	if !ValidImportID(id) {
		return "", errors.New("invalid job id")
	}
	return p + under + "/" + url.PathEscape(id), nil
}

// CheckImport signs in to another account and reports its folders and
// sizes without copying anything. It may take a while (one STATUS or
// FETCH per folder), so it has no overall timeout: bound it with ctx.
func (c *Client) CheckImport(ctx context.Context, storageID string, src ImportSource) (ImportCheck, error) {
	var r ImportCheck
	p, err := mailboxPath(storageID)
	if err != nil {
		return r, err
	}
	err = c.doWith(ctx, c.stream, http.MethodPost, p+PathImportsCheck, src, &r)
	return r, err
}

// StartImport starts an IMAP import; the job waits until it may run.
func (c *Client) StartImport(ctx context.Context, storageID string, start ImportStart) (ImportJob, error) {
	var j ImportJob
	p, err := mailboxPath(storageID)
	if err != nil {
		return j, err
	}
	err = c.do(ctx, http.MethodPost, p+PathImports, start, &j)
	return j, err
}

// CreateUpload declares a file to import and returns its job (state
// uploading); send the bytes with UploadPart.
func (c *Client) CreateUpload(ctx context.Context, storageID string, req UploadRequest) (ImportJob, error) {
	var j ImportJob
	p, err := mailboxPath(storageID)
	if err != nil {
		return j, err
	}
	err = c.do(ctx, http.MethodPost, p+PathUploads, req, &j)
	return j, err
}

// UploadPart sends size bytes (at most MaxUploadPart) of an upload that
// start at offset, which must be what the service has received so far
// (ImportJob.Received; 409 otherwise, then ask ImportJob and go on from
// there). It returns how many bytes the service has now. After the last
// part the job moves on to checking by itself. Not bounded by the 30 s
// timeout: ctx and an idle timeout end it.
func (c *Client) UploadPart(ctx context.Context, storageID, id string, offset int64, part io.Reader, size int64) (int64, error) {
	p, err := jobPath(storageID, id, PathUploads)
	if err != nil {
		return 0, err
	}
	if size <= 0 || size > MaxUploadPart || offset < 0 {
		return 0, errors.New("invalid upload part")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, base+p+"?offset="+strconv.FormatInt(offset, 10), io.LimitReader(part, size))
	if err != nil {
		return 0, err
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := c.stream.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	var pr UploadProgress
	err = decodeAnswer(resp, &pr)
	return pr.Received, err
}

// ResumeImport starts a file job that is ready, or continues a paused or
// interrupted IMAP job with the password.
func (c *Client) ResumeImport(ctx context.Context, storageID, id string, r ImportResume) (ImportJob, error) {
	var j ImportJob
	p, err := jobPath(storageID, id, PathImports)
	if err != nil {
		return j, err
	}
	err = c.do(ctx, http.MethodPost, p+"/start", r, &j)
	return j, err
}

// ImportJobs lists a mailbox's import jobs, newest first (without
// failures).
func (c *Client) ImportJobs(ctx context.Context, storageID string) ([]ImportJob, error) {
	var js []ImportJob
	p, err := mailboxPath(storageID)
	if err != nil {
		return nil, err
	}
	err = c.do(ctx, http.MethodGet, p+PathImports, nil, &js)
	return js, err
}

// ImportJob returns one job with its failures.
func (c *Client) ImportJob(ctx context.Context, storageID, id string) (ImportJob, error) {
	var j ImportJob
	p, err := jobPath(storageID, id, PathImports)
	if err != nil {
		return j, err
	}
	err = c.do(ctx, http.MethodGet, p, nil, &j)
	return j, err
}

// CancelImport cancels a job that has not finished (it ends cancelled;
// what was copied stays) and waits for it to stop, or removes a finished
// job from the list.
func (c *Client) CancelImport(ctx context.Context, storageID, id string) error {
	p, err := jobPath(storageID, id, PathImports)
	if err != nil {
		return err
	}
	return c.doWith(ctx, c.stream, http.MethodDelete, p, nil, nil)
}

// Export streams all mail of a mailbox as a zip file (see "Export" in
// the architecture). The caller must close the reader; ctx and an idle
// timeout end the stream. An error after the stream started shows as a
// read error (the zip is then incomplete).
func (c *Client) Export(ctx context.Context, storageID string) (io.ReadCloser, error) {
	p, err := mailboxPath(storageID)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+p+PathExport, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.stream.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		return nil, answerError(resp)
	}
	return resp.Body, nil
}

// Directions of an archived message.
const (
	ArchiveIn  = "in"
	ArchiveOut = "out"
)

// ArchiveEntry is an archived message as listed (#41).
type ArchiveEntry struct {
	ID string `json:"id"`
	// Mailbox is the address of the mailbox the message reached or left.
	Mailbox    string    `json:"mailbox"`
	Direction  string    `json:"direction"`
	Sender     string    `json:"sender"`
	Recipients []string  `json:"recipients"`
	Subject    string    `json:"subject"`
	Date       time.Time `json:"date"`
	MessageID  string    `json:"message_id"`
	Size       int64     `json:"size"`
	Archived   time.Time `json:"archived"`
}

// ArchiveResult is one page of an archive search, newest first. Next
// continues it ("" when nothing more was found).
type ArchiveResult struct {
	Entries []ArchiveEntry `json:"entries"`
	Next    string         `json:"next,omitempty"`
}

// ArchiveSearch says what to look for in a domain's archive: Text in
// sender, recipients, subject and mailbox (without case), the time it was
// archived, and Cursor to go on (an ArchiveResult's Next).
type ArchiveSearch struct {
	Domain string
	Text   string
	After  time.Time
	Before time.Time
	Cursor string
}

func (q ArchiveSearch) values() url.Values {
	v := url.Values{"domain": {q.Domain}}
	if q.Text != "" {
		v.Set("q", q.Text)
	}
	if !q.After.IsZero() {
		v.Set("after", q.After.UTC().Format(time.RFC3339))
	}
	if !q.Before.IsZero() {
		v.Set("before", q.Before.UTC().Format(time.RFC3339))
	}
	if q.Cursor != "" {
		v.Set("cursor", q.Cursor)
	}
	return v
}

// SearchArchive lists a page of a domain's archived messages.
func (c *Client) SearchArchive(ctx context.Context, q ArchiveSearch) (ArchiveResult, error) {
	var r ArchiveResult
	err := c.do(ctx, http.MethodGet, PathArchive+"?"+q.values().Encode(), nil, &r)
	return r, err
}

// ArchivedMessage streams an archived message of a domain. The caller
// closes it.
func (c *Client) ArchivedMessage(ctx context.Context, domain, id string) (io.ReadCloser, error) {
	return c.get(ctx, PathArchiveMsg+"?"+url.Values{"domain": {domain}, "id": {id}}.Encode())
}

// ExportArchive streams the matching messages of a domain's archive as a
// zip file. The caller closes it.
func (c *Client) ExportArchive(ctx context.Context, q ArchiveSearch) (io.ReadCloser, error) {
	q.Cursor = ""
	return c.get(ctx, PathArchiveZip+"?"+q.values().Encode())
}

// get streams the answer to a GET.
func (c *Client) get(ctx context.Context, path string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.stream.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		return nil, answerError(resp)
	}
	return resp.Body, nil
}
