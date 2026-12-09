package control

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/lang"
	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/store"
)

// Notifications by mail (issue #24): when something needs an admin,
// OwnMail mails them instead of waiting until someone opens the
// administration. A round looks at what is wrong now (the mail host's
// certificate, the disk, backups, blocked mailboxes, the domains' DNS
// records and the certificates of their own names) and compares it with
// what was reported before (store.Notice). Problems of the server itself
// that the status page shows are looked at too (notifyserver.go): the mail
// host's DNS records and reverse name, outgoing port 25, the relay, the
// queue and the ports of the mail service.
//
// What is reported:
//
//   - a problem that is new is mailed at once;
//   - one that lasts is mailed again after noticeRemindAfter;
//   - one that is over is forgotten, without a mail, so it is mailed again
//     when it comes back.
//
// What one round finds for one admin goes out as one mail, from
// no-reply@<mail host> (the mail service accepts that sender; the mail
// host's SPF record covers it). Problems of the whole server go to the
// admins who manage the whole server, problems of a domain also to the
// admins of that domain; an admin who turned the mails off gets none. A
// problem stays unreported (and is tried again next round) while there is
// no mail host name or no mail service, or while sending failed to
// everyone it was for.

// noticeTick is how often RunNotifications looks; a backup that ended or
// a mailbox that was blocked makes it look at once. noticeDNSEvery is how
// often a domain's DNS records are looked up. Variables for tests.
var (
	noticeTick     = time.Hour
	noticeDNSEvery = 6 * time.Hour
)

const (
	// noticeRemindAfter: a problem that lasts is mailed again after this.
	noticeRemindAfter = 7 * 24 * time.Hour
	// noticeSender is the local part of the sender at the mail host.
	noticeSender = "no-reply"
	// noticeDiskMargin: the disk counts as nearly full below this many
	// times the free space the mail service needs to accept mail.
	noticeDiskMargin = 2
	// noticeBadChecks: DNS records and the problems of the server itself
	// are reported once this many checks in a row found them, so a change
	// on its way through the nameservers, or a relay down for a few
	// minutes, is not. A check whose lookup failed counts for nothing.
	noticeBadChecks = 2
)

// IDs of notices; backups add ":<target id>", blocked mailboxes
// ":<storage id>", the DNS records, the own name's certificate and the
// TLS reports of a domain ":<domain>", a server address in a blocklist
// ":<address>". The problems of the server itself (notifyserver.go) are
// one notice each, without a suffix.
const (
	noticeCertificate    = "certificate"
	noticeDisk           = "disk"
	noticeBackupFailed   = "backup-failed"
	noticeBackupOverdue  = "backup-overdue"
	noticeBlocked        = "blocked"
	noticeDNS            = "dns"
	noticeOwnCertificate = "own-certificate"
	noticeListed         = "listed"
	noticeMailHost       = "mail-host"
	noticePTR            = "ptr"
	noticeOutbound       = "outbound-port"
	noticeRelay          = "relay"
	noticeQueue          = "queue"
	noticeListeners      = "listeners"
)

// MailSender is the part of the mail service's admin socket that sends a
// message of OwnMail itself; *config.Client satisfies it.
type MailSender interface {
	Send(ctx context.Context, m config.OutgoingMail) error
}

// notifier wakes RunNotifications and keeps what the checks found. It
// lives in memory only: after a start, the checks begin anew, and what was
// reported before stays reported until a check finds it over.
type notifier struct {
	wake chan struct{}
	// mu serializes rounds and guards dns and server.
	mu sync.Mutex
	// dns is the newest DNS check of each active domain.
	dns map[string]*dnsWatch
	// server are the checks of the server itself, by notice id.
	server map[string]*problemWatch
}

// dnsWatch is what the DNS checks of a domain found: bad counts the checks
// in a row that found records missing or wrong, wrong lists them. right
// are the optional records watched once found right (watchedOptional),
// by recordKey.
type dnsWatch struct {
	checkedAt time.Time
	bad       int
	wrong     []wrongRecord
	right     map[string]bool
}

func newNotifier() *notifier {
	return &notifier{wake: make(chan struct{}, 1), dns: map[string]*dnsWatch{}, server: map[string]*problemWatch{}}
}

// poke makes RunNotifications look at once (one pending wake-up is enough).
func (n *notifier) poke() {
	if n == nil {
		return
	}
	select {
	case n.wake <- struct{}{}:
	default:
	}
}

// notice is one problem as an admin reads it.
type notice struct {
	id string
	// domain is the mail domain it is about; "" for the whole server.
	domain string
	// title is one line; alone in a mail it is the subject.
	title phrase
	// text says what it means and what to do.
	text phrase
	// page is the place in the administration (after /admin/), "" for none.
	page string
}

// RunNotifications mails admins about problems until ctx ends.
func (s *Service) RunNotifications(ctx context.Context) {
	tick := time.NewTicker(noticeTick)
	defer tick.Stop()
	for {
		if err := s.notifyRound(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("notifying admins by mail failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.notices.wake:
		}
	}
}

// notifyRound looks at what is wrong now and mails what is due.
func (s *Service) notifyRound(ctx context.Context) error {
	s.notices.mu.Lock()
	defer s.notices.mu.Unlock()
	now := s.now()
	reported, err := s.store.Notices(ctx)
	if err != nil {
		return err
	}
	byID := map[string]store.Notice{}
	for _, n := range reported {
		byID[n.ID] = n
	}
	current, checked := s.currentProblems(ctx, now, byID)
	var over []string
	for _, n := range reported {
		if !slices.ContainsFunc(current, func(c notice) bool { return c.id == n.ID }) && checked[noticeKind(n.ID)] {
			over = append(over, n.ID)
		}
	}
	if err := s.store.DeleteNotices(ctx, over); err != nil {
		return err
	}
	var due []notice
	for _, c := range current {
		if n, ok := byID[c.id]; ok {
			if now.Sub(n.SentAt) < noticeRemindAfter {
				continue
			}
			c.text = c.text.and(words("since", "date", day(n.Since)))
		}
		due = append(due, c)
	}
	if len(due) == 0 {
		return nil
	}
	done, err := s.mailNotices(ctx, due)
	if err != nil {
		return err
	}
	for _, c := range due {
		if !done[c.id] {
			continue
		}
		since := now
		if n, ok := byID[c.id]; ok {
			since = n.Since
		}
		if err := s.store.PutNotice(ctx, store.Notice{ID: c.id, Since: since, SentAt: now}); err != nil {
			return err
		}
	}
	return nil
}

// noticeKind is the kind of problem a notice id names.
func noticeKind(id string) string {
	kind, _, _ := strings.Cut(id, ":")
	return kind
}

// currentProblems lists what is wrong now. checked tells which kinds could
// be looked at: a notice of a kind that could not (the mail service did
// not answer) is not over just because it is missing.
func (s *Service) currentProblems(ctx context.Context, now time.Time, reported map[string]store.Notice) (list []notice, checked map[string]bool) {
	checked = map[string]bool{}
	var status *config.Status
	if s.mail != nil {
		sctx, cancel := context.WithTimeout(ctx, mailTimeout)
		st, err := s.mail.Status(sctx)
		cancel()
		if err == nil {
			status = &st
			checked[noticeCertificate], checked[noticeDisk] = true, true
			if n, ok := certificateNotice(s.MailHost(), st.CertificateExpires, now); ok {
				list = append(list, n)
			}
			if n, ok := diskNotice(st); ok {
				list = append(list, n)
			}
			if n, ok := s.listedProblem(ctx); ok {
				checked[noticeListed] = true
				list = append(list, n...)
			}
			blocked, err := s.blockedProblems(ctx, st)
			if err == nil {
				checked[noticeBlocked] = true
				list = append(list, blocked...)
			} else if ctx.Err() == nil {
				slog.Warn("notifications: the mailboxes could not be read", "err", err)
			}
		} else if ctx.Err() == nil {
			slog.Warn("notifications: the mail service could not be asked about its state", "err", err)
		}
	}
	server, serverChecked := s.serverProblems(ctx, now, status, reported)
	list = append(list, server...)
	for kind, ok := range serverChecked {
		checked[kind] = ok
	}
	domains, err := s.store.MailDomains(ctx)
	if err == nil {
		checked[noticeOwnCertificate] = true
		list = append(list, s.ownCertificateProblems(domains, now)...)
		if dns, ok := s.dnsProblems(ctx, now, domains, reported); ok {
			checked[noticeDNS] = true
			list = append(list, dns...)
		}
		if tls, ok := s.tlsProblems(ctx, now, domains); ok {
			checked[noticeTLS] = true
			list = append(list, tls...)
		}
	} else if ctx.Err() == nil {
		slog.Warn("notifications: the mail domains could not be read", "err", err)
	}
	backups, err := s.backupProblems(ctx, now)
	if err == nil {
		checked[noticeBackupFailed], checked[noticeBackupOverdue] = true, true
		list = append(list, backups...)
	} else if ctx.Err() == nil {
		slog.Warn("notifications: the backup targets could not be read", "err", err)
	}
	return list, checked
}

// certificateNotice: the mail host's certificate expires within
// certWarnBefore, which means renewing it failed (it is renewed well
// before that). None while there is no certificate yet: the status page
// says so, and one is requested once the name points here.
func certificateNotice(host string, expires, now time.Time) (notice, bool) {
	if expires.IsZero() {
		return notice{}, false
	}
	left := expires.Sub(now)
	if left >= certWarnBefore {
		return notice{}, false
	}
	n := notice{id: noticeCertificate, page: "#/status"}
	if left <= 0 {
		n.title = words("cert_expired_title_server")
		if host != "" {
			n.title = words("cert_expired_title", "host", host)
		}
		n.text = words("cert_expired_text")
	} else {
		left := days(int(left.Hours() / 24))
		n.title = words("cert_expiring_title_server", "days", left)
		if host != "" {
			n.title = words("cert_expiring_title", "host", host, "days", left)
		}
		n.text = words("cert_expiring_text")
	}
	return n, true
}

// diskNotice: the disk where the mail service keeps mail is nearly full.
func diskNotice(st config.Status) (notice, bool) {
	if st.DiskFreeBytes == nil || st.DiskMinFreeBytes <= 0 {
		return notice{}, false
	}
	free, need := *st.DiskFreeBytes, st.DiskMinFreeBytes
	if free >= noticeDiskMargin*need {
		return notice{}, false
	}
	n := notice{id: noticeDisk, page: "#/status"}
	if free < need {
		n.title = words("disk_full_title")
		n.text = words("disk_full_text", "free", size(free), "need", size(need))
	} else {
		n.title = words("disk_low_title")
		n.text = words("disk_low_text", "free", size(free), "need", size(need))
	}
	return n, true
}

// backupProblems: backup targets whose newest backup failed, and those
// without a backup that worked for longer than their alert days.
func (s *Service) backupProblems(ctx context.Context, now time.Time) ([]notice, error) {
	targets, err := s.store.BackupTargets(ctx)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, t := range targets {
		if !t.RestoreOnly {
			ids = append(ids, t.ID)
		}
	}
	last, lastOK, err := s.store.LastBackupRuns(ctx, ids)
	if err != nil {
		return nil, err
	}
	stopped := backupRunMessage(codeStopped, "")
	var list []notice
	for _, t := range targets {
		if t.RestoreOnly {
			continue
		}
		page := "#/backups/" + t.ID
		// A backup cut off because the server stopped runs again when it
		// is back: not a failure to tell anyone about.
		if r := last[t.ID]; r != nil && r.Status == store.BackupFailed && r.Error != stopped {
			text := words("backup_failed_text")
			if r.Error != "" {
				text = words("backup_failed_text_reason", "reason", backupReason(r.Error))
			}
			list = append(list, notice{id: noticeBackupFailed + ":" + t.ID, title: words("backup_failed_title", "target", t.Name), text: text, page: page})
		}
		if backupOverdue(t, lastOK[t.ID], now) {
			text := words("backup_overdue_text", "days", days(t.AlertDays))
			if ok := lastOK[t.ID]; ok != nil {
				text = text.and(words("backup_overdue_last", "date", day(ok.FinishedAt)))
			} else {
				text = text.and(words("backup_overdue_none"))
			}
			list = append(list, notice{id: noticeBackupOverdue + ":" + t.ID, title: words("backup_overdue_title", "target", t.Name, "days", days(t.AlertDays)), text: text, page: page})
		}
	}
	return list, nil
}

// blockedProblems: mailboxes the mail service stopped from sending (it
// does so when a mailbox behaves as if its password was stolen).
func (s *Service) blockedProblems(ctx context.Context, st config.Status) ([]notice, error) {
	if !slices.ContainsFunc(st.Mailboxes, func(m config.MailboxStatus) bool { return m.Blocked }) {
		return nil, nil
	}
	boxes, err := s.store.Mailboxes(ctx, "")
	if err != nil {
		return nil, err
	}
	byStorage := map[string]store.Mailbox{}
	for _, b := range boxes {
		byStorage[b.StorageID] = b
	}
	var list []notice
	for _, m := range st.Mailboxes {
		b, ok := byStorage[m.StorageID]
		if !m.Blocked || !ok {
			continue
		}
		addr := b.LocalPart + "@" + b.Domain
		// The reason is the mail service's English words.
		text := words("blocked_text")
		if r := strings.TrimSpace(m.BlockedReason); r != "" {
			text = words("blocked_text_reason", "reason", r)
		}
		list = append(list, notice{id: noticeBlocked + ":" + m.StorageID, domain: b.Domain,
			title: words("blocked_title", "address", addr), text: text,
			page: "#/domains/" + b.Domain + "/mailboxes/" + b.LocalPart})
	}
	return list, nil
}

// ownCertificateProblems: the certificate of a domain's own name for mail
// programs expires within certWarnBefore (renewing it failed). None for a
// name that never had one: the DNS records say what is missing.
func (s *Service) ownCertificateProblems(domains []store.MailDomain, now time.Time) []notice {
	var list []notice
	for _, d := range domains {
		if !d.Active || d.ClientHost == "" {
			continue
		}
		end := s.ownCertNotAfter(d.ClientHost)
		if end.IsZero() || end.Sub(now) >= certWarnBefore {
			continue
		}
		n := notice{id: noticeOwnCertificate + ":" + d.Domain, domain: d.Domain, page: "#/domains/" + d.Domain + "/settings"}
		if left := end.Sub(now); left <= 0 {
			n.title = words("cert_expired_title", "host", d.ClientHost)
			n.text = words("own_cert_expired_text", "domain", d.Domain, "server", s.MailHost(), "host", d.ClientHost)
		} else {
			n.title = words("cert_expiring_title", "host", d.ClientHost, "days", days(int(left.Hours()/24)))
			n.text = words("own_cert_expiring_text", "host", d.ClientHost)
		}
		list = append(list, n)
	}
	return list
}

// dnsProblems: active domains whose DNS records were missing or wrong in
// noticeBadChecks checks in a row (each domain is looked up every
// noticeDNSEvery). A domain reported before stays reported until a check
// finds its records right, also while the first checks after a start have
// not settled yet. ok is false while there is no mail host name.
func (s *Service) dnsProblems(ctx context.Context, now time.Time, domains []store.MailDomain, reported map[string]store.Notice) (list []notice, ok bool) {
	if s.MailHost() == "" {
		return nil, false
	}
	watches := s.notices.dns
	active := map[string]bool{}
	for _, d := range domains {
		if !d.Active {
			continue
		}
		active[d.Domain] = true
		w := watches[d.Domain]
		if w == nil {
			w = &dnsWatch{}
			watches[d.Domain] = w
		}
		if w.checkedAt.IsZero() || now.Sub(w.checkedAt) >= noticeDNSEvery {
			recs, err := s.MailRecords(ctx, System, d.Domain)
			switch {
			case err == nil:
				w.checkedAt = now
				// A check whose lookups failed tells nothing unless it
				// found something wrong anyway.
				wrong, unknown := wrongRecords(recs, w.right)
				switch {
				case len(wrong) > 0:
					w.bad, w.wrong = w.bad+1, wrong
				case !unknown:
					w.bad, w.wrong = 0, nil
				}
				w.right = rightRecords(recs, w.right)
			case ctx.Err() != nil:
				return nil, false
			default:
				slog.Warn("notifications: the DNS records of a domain could not be checked", "domain", d.Domain, "err", err)
			}
		}
		_, was := reported[noticeDNS+":"+d.Domain]
		if w.bad < noticeBadChecks && !(was && (w.bad > 0 || w.checkedAt.IsZero())) {
			continue
		}
		text := words("dns_text")
		if len(w.wrong) > 0 {
			text = words("dns_text_list")
			for _, r := range w.wrong {
				key := "dns_different"
				if r.missing {
					key = "dns_missing"
				}
				text = text.and(words(key, "type", r.typ, "name", r.name))
			}
		}
		text = text.and(words("dns_text_end"))
		list = append(list, notice{id: noticeDNS + ":" + d.Domain, domain: d.Domain,
			title: words("dns_title", "domain", d.Domain), text: text, page: "#/domains/" + d.Domain + "/dns"})
	}
	for d := range watches {
		if !active[d] {
			delete(watches, d)
		}
	}
	return list, true
}

// wrongRecords names the records a domain needs that are missing or
// different; unknown tells whether a lookup failed. Optional records count
// only once they were found right (wasRight, by recordKey) and only those
// of a feature that is on (watchedOptional: they are listed only then);
// those never entered stay quiet. The records of the mail host itself are
// checked once for the whole server (mailHostProblem).
func wrongRecords(recs MailRecords, wasRight map[string]bool) (wrong []wrongRecord, unknown bool) {
	return judgedRecords(recs.Records, func(r MailRecord) bool {
		if strings.HasPrefix(r.Kind, "mail-host") {
			return false
		}
		return !r.Optional || watchedOptional[r.Kind] && wasRight[recordKey(r)]
	})
}

// judgedRecords names the records among recs that counts says matter and
// that are missing or different; unknown tells whether a lookup of one of
// them failed.
func judgedRecords(recs []MailRecord, counts func(MailRecord) bool) (wrong []wrongRecord, unknown bool) {
	for _, r := range recs {
		if !counts(r) {
			continue
		}
		switch r.Status {
		case RecordMissing:
			wrong = append(wrong, wrongRecord{typ: r.Type, name: r.FQDN, missing: true})
		case RecordDifferent:
			wrong = append(wrong, wrongRecord{typ: r.Type, name: r.FQDN})
		case RecordUnknown:
			unknown = true
		}
	}
	return wrong, unknown
}

// watchedOptional are the kinds of optional records that matter while
// their feature is on: MTA-STS (the policy's name and id) and the domain's
// own name for mail programs. Once found right, they are reported when
// they go missing or change.
var watchedOptional = map[string]bool{
	MailRecordMTASTS:         true,
	MailRecordMTASTSTXT:      true,
	MailRecordClientHost:     true,
	MailRecordClientHostA:    true,
	MailRecordClientHostAAAA: true,
}

// recordKey names a record across checks.
func recordKey(r MailRecord) string {
	return r.Kind + " " + r.Type + " " + r.FQDN
}

// rightRecords are the watched optional records found right now, or found
// right before and not known to be right now (missing, different or not
// looked up). Records no longer listed (their feature was turned off) are
// forgotten.
func rightRecords(recs MailRecords, before map[string]bool) map[string]bool {
	out := map[string]bool{}
	for _, r := range recs.Records {
		if !watchedOptional[r.Kind] {
			continue
		}
		if k := recordKey(r); r.Status == RecordOK || before[k] {
			out[k] = true
		}
	}
	return out
}

// wrongRecord is a record a domain needs that is missing or has another
// value.
type wrongRecord struct {
	typ, name string
	missing   bool
}

// mailNotices mails each admin the notices that concern them: all to the
// admins of the whole server, those of their domains to the admins of
// some domains; none to an admin who turned the mails off. done tells for
// each notice whether it counts as mailed: someone got it, or there was
// nobody to send it to. A notice whose every mail failed is tried again
// next round; nothing counts as mailed while there is no mail host name or
// no mail service.
func (s *Service) mailNotices(ctx context.Context, due []notice) (done map[string]bool, err error) {
	done = map[string]bool{}
	sender, ok := s.mail.(MailSender)
	host := s.MailHost()
	if !ok || host == "" {
		return done, nil
	}
	admins, err := s.store.Admins(ctx)
	if err != nil {
		return nil, err
	}
	var some []string
	for _, a := range admins {
		if a.DomainsOnly {
			some = append(some, a.ID)
		}
	}
	domainsOf, err := s.store.AdminDomains(ctx, some...)
	if err != nil {
		return nil, err
	}
	meant := map[string]int{} // notice id → admins it is for
	sent := map[string]bool{}
	var errs []error
	for _, a := range admins {
		if a.NoNotices {
			continue
		}
		var mine []notice
		for _, n := range due {
			if !a.DomainsOnly || n.domain != "" && slices.Contains(domainsOf[a.ID], n.domain) {
				mine = append(mine, n)
				meant[n.id]++
			}
		}
		if len(mine) == 0 {
			continue
		}
		m := noticeMail(host, a, mine)
		sctx, cancel := context.WithTimeout(ctx, mailTimeout)
		err := sender.Send(sctx, m)
		cancel()
		if err != nil {
			errs = append(errs, fmt.Errorf("to %s: %w", a.Email, err))
			continue
		}
		titles := make([]string, len(mine))
		for i, n := range mine {
			titles[i] = n.title.in(lang.English)
			sent[n.id] = true
		}
		s.record(ctx, System, "notice.sent", a.Email, strings.Join(titles, "; "))
	}
	if err := errors.Join(errs...); err != nil {
		slog.Warn("a notice could not be mailed to every admin", "err", err)
	}
	for _, n := range due {
		done[n.id] = sent[n.id] || meant[n.id] == 0
	}
	return done, nil
}

// noticeMail is the mail of the notices to admin a, in their language.
func noticeMail(host string, a store.Admin, due []notice) config.OutgoingMail {
	t := lang.Of(a.Language)
	subject := due[0].title.in(t)
	if len(due) > 1 {
		subject = words("subject_many", "count", strconv.Itoa(len(due)), "host", host).in(t)
	}
	var b strings.Builder
	b.WriteString(words("hello").in(t))
	if len(due) == 1 {
		b.WriteString(words("intro_one", "host", host).in(t))
	} else {
		b.WriteString(words("intro_many", "host", host).in(t))
	}
	var domains []string
	for _, n := range due {
		title := n.title.in(t)
		b.WriteString(title + "\n" + strings.Repeat("-", len([]rune(title))) + "\n")
		b.WriteString(n.text.in(t) + "\n")
		if n.page != "" {
			b.WriteString("https://" + host + "/admin/" + n.page + "\n")
		}
		b.WriteString("\n")
		if n.domain != "" && !slices.Contains(domains, n.domain) {
			domains = append(domains, n.domain)
		}
	}
	if a.DomainsOnly {
		b.WriteString(words("footer_domains", "domains", strings.Join(domains, ", "), "host", host).in(t))
	} else {
		b.WriteString(words("footer_server", "host", host).in(t))
	}
	b.WriteString("https://" + host + "/admin/" + noticesPage + "\n")
	return config.OutgoingMail{From: noticeSender + "@" + host, To: a.Email, FromName: "OwnMail", Subject: subject, Text: b.String()}
}

// noticesPage is where an admin turns the mails off (after /admin/).
const noticesPage = "#/admins/notices"

// plural is "1 day" or "3 days".
func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// formatBytes is a size for people: "512 MB", "1.5 GB".
func formatBytes(n int64) string {
	const mb, gb = 1 << 20, 1 << 30
	switch {
	case n >= gb:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/gb), ".0") + " GB"
	case n >= mb:
		return fmt.Sprintf("%d MB", n/mb)
	default:
		return fmt.Sprintf("%d KB", n/1024)
	}
}
