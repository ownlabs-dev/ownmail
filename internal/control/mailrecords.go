package control

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/dns"
	"github.com/ownlabs-dev/ownmail/internal/mailsetup"
	"github.com/ownlabs-dev/ownmail/internal/store"
)

// DNS records of a mail domain: OwnMail knows which records a mail domain
// needs, lists them for the person to enter at their DNS provider and
// checks them at the authoritative nameservers. It never writes DNS.
//
//	MX    @                      10 <mail_host>.
//	TXT   @ (SPF)                v=spf1 mx -all         mx inserted into an existing SPF record
//	TXT   <selector>._domainkey  v=DKIM1; k=rsa; p=…
//	TXT   _dmarc                 v=DMARC1; p=none; …    an existing policy is fine
//	SRV   _submissions._tcp      0 1 465 <mail_host>.   optional (*)
//	SRV   _imaps._tcp            0 1 993 <mail_host>.   optional (*)
//	CNAME autoconfig             <mail_host>.           optional
//	CNAME autodiscover           <mail_host>.           optional
//	CNAME <own name>             <mail_host>.           optional, with an own name (clienthost.go)
//	A/AAAA <own name>            the server's addresses instead, when chosen
//
// (*) to the domain's own name for mail programs while it is in use (its
// certificate is valid); one to the mail host is fine as well.
//	SRV   _caldavs._tcp          0 1 443 <mail_host>.   optional (calendars)
//	TXT   _caldavs._tcp          path=/dav/             optional
//	SRV   _carddavs._tcp         0 1 443 <mail_host>.   optional (contacts)
//	TXT   _carddavs._tcp         path=/dav/             optional
//
// The optional records only let programs set themselves up with the address
// and password; mail is delivered and accepted without them.
//
// The mail host itself needs records too, listed with every domain:
//
//	A/AAAA <mail_host>           the server's public addresses
//	TXT    <mail_host> (SPF)     v=spf1 a -all          a inserted into an existing SPF record
//
// because mail programs connect to it, and bounces (null sender: SPF checks
// the HELO name) and mail forwarded with an SRS address of the mail host
// are sent under its name. Its reverse name (PTR) can only be set by the
// hosting provider; MailRecords says whether it fits.

// Kinds of mail records.
const (
	MailRecordMX   = "mx"
	MailRecordSPF  = "spf"
	MailRecordDKIM = "dkim"
	// MTA-STS: the name senders fetch the policy from (CNAME to the mail
	// host) and the TXT record with the policy's id.
	MailRecordMTASTS    = "mta-sts"
	MailRecordMTASTSTXT = "mta-sts-txt"
	// TLS reports: where sending servers report how encrypted delivery
	// went (_smtp._tls).
	MailRecordTLSRPT = "tls-rpt"
	// MailRecordDKIMNext is the record of a new key that waits for it to
	// sign; MailRecordDKIMOld the record of a key that was replaced.
	MailRecordDKIMNext       = "dkim-next"
	MailRecordDKIMOld        = "dkim-old"
	MailRecordDMARC          = "dmarc"
	MailRecordSRVSubmissions = "srv-submissions"
	MailRecordSRVIMAPS       = "srv-imaps"
	MailRecordAutoconfig     = "autoconfig"
	MailRecordAutodiscover   = "autodiscover"
	// The domain's own name for mail programs: a CNAME to the mail host,
	// or A and AAAA records with the server's addresses.
	MailRecordClientHost     = "client-host"
	MailRecordClientHostA    = "client-host-a"
	MailRecordClientHostAAAA = "client-host-aaaa"
	// Discovery of calendars and contacts (RFC 6764).
	MailRecordSRVCalDAV  = "srv-caldav"
	MailRecordTXTCalDAV  = "txt-caldav"
	MailRecordSRVCardDAV = "srv-carddav"
	MailRecordTXTCardDAV = "txt-carddav"
	// MailRecordHostSPF is the SPF record of the mail host itself;
	// MailRecordHostA and MailRecordHostAAAA its addresses.
	MailRecordHostSPF  = "mail-host-spf"
	MailRecordHostA    = "mail-host-a"
	MailRecordHostAAAA = "mail-host-aaaa"
)

// States of a mail record. RecordConflict is used inside (judge) and
// answered as RecordDifferent: what is there must be changed by hand.
const (
	RecordOK        = "ok"
	RecordMissing   = "missing"
	RecordDifferent = "different"
	RecordConflict  = "conflict"
	RecordUnknown   = "unknown"
)

// recordTTL is the TTL suggested for every record, in seconds.
const recordTTL = 3600

const (
	defaultSPF = "v=spf1 mx -all"
	// defaultHostSPF allows the mail host's own addresses.
	defaultHostSPF = "v=spf1 a -all"
	defaultDMARC   = "v=DMARC1; p=none; adkim=r; aspf=r"
	// maxSPFLookups is RFC 7208's limit of mechanisms that need a lookup.
	maxSPFLookups = 10
	// maxTXTString is the longest single string of a TXT record; longer
	// values are split, which some providers need done by hand.
	maxTXTString = 255
)

// MailRecord is one record a mail domain needs, with what the
// authoritative nameservers answer for it.
type MailRecord struct {
	Kind string `json:"kind"`
	Type string `json:"type"`
	// Name is relative to the mail domain ("@" is the name itself); names
	// outside it (the mail host) are given in full.
	Name string `json:"name"`
	FQDN string `json:"fqdn"`
	// Want is the value to enter; TTL a suggestion in seconds.
	Want  string   `json:"want"`
	TTL   int      `json:"ttl"`
	Found []string `json:"found"`
	// Status is ok, missing, different or unknown (the lookup failed).
	Status string `json:"status"`
	Note   string `json:"note"`
	// NoteWords is Note as codes with values, for the web to word it.
	NoteWords []Words `json:"note_words,omitempty"`
	// Optional records are recommended, not needed for mail to work.
	Optional bool `json:"optional"`
}

// MailRecords lists the records of a mail domain to enter at its DNS
// provider, with how they stand now. PTR says whether the reverse name of
// the server's addresses is the mail host (only the hosting provider can
// set it). CanApply is always false and ApplyNote says why: OwnMail never
// changes DNS (kept so the answer keeps its shape).
type MailRecords struct {
	Domain    string          `json:"domain"`
	MailHost  string          `json:"mail_host"`
	Records   []MailRecord    `json:"records"`
	PTR       MailHealthCheck `json:"ptr"`
	CanApply  bool            `json:"can_apply"`
	ApplyNote string          `json:"apply_note"`
	// ZoneFile and AgentInstructions hold the records that are missing or
	// different, as a zone file and as instructions for an AI agent
	// (mailrecords_copy.go); both are "" when nothing needs to be entered.
	ZoneFile          string `json:"zone_file"`
	AgentInstructions string `json:"agent_instructions"`
}

const applyNote = "Enter these records at your DNS provider. They are checked again every time this list is opened."

// mailRecordSpec is one record a mail domain needs.
type mailRecordSpec struct {
	kind string
	typ  string
	sub  string // name relative to the mail domain
	want string // the value to publish (for SPF: when there is none yet)
	// optional records are recommended only (the names mail, calendar
	// and contacts programs look up to set themselves up).
	optional bool
	// target of an SRV record when it is not the mail host (the domain's
	// own name for mail programs); one to the mail host is fine too.
	target string
	// note replaces the note of the judgement when set (for the old and
	// the new DKIM key).
	note text
	// onlyIfFound: the row is left out when the record is not there (the
	// record of a replaced key, once it may go).
	onlyIfFound bool
	// mx are the MX records wanted (want joins them); the mail host alone
	// when empty.
	mx []mxValue
	// mech is the SPF mechanism that allows this server ("mx" when empty).
	mech string
}

func (s *Service) mailRecordSpecs(ctx context.Context, md store.MailDomain, host string) ([]mailRecordSpec, error) {
	domain := md.Domain
	// Mail programs find the domain's own name in the SRV records once it
	// is in use.
	srvHost := host
	if own := s.clientHostInUse(md); own != "" {
		srvHost = own
	}
	// With incoming relays (incomingrelay.go), the MX records point to
	// them too, or only to them; then mx no longer names this server in
	// SPF, so it is named by name.
	mx := s.wantedMX(host)
	var mxWant []string
	for _, m := range mx {
		mxWant = append(mxWant, m.String())
	}
	spf := mailRecordSpec{kind: MailRecordSPF, typ: "TXT", sub: "@", want: defaultSPF}
	if s.receivesThroughRelay(host) {
		spf.mech = "a:" + host
		spf.want = "v=spf1 " + spf.mech + " -all"
	}
	specs := []mailRecordSpec{
		{kind: MailRecordMX, typ: "MX", sub: "@", want: strings.Join(mxWant, ", "), mx: mx},
		spf,
	}
	keys, err := s.store.DKIMKeys(ctx, domain)
	if err != nil {
		return nil, storeError(err)
	}
	for _, k := range keys {
		if k.State == store.DKIMActive {
			specs = append(specs, mailRecordSpec{kind: MailRecordDKIM, typ: "TXT", sub: k.Selector + "._domainkey", want: dkimRecord(k)})
			break
		}
	}
	// A key change: the new key's record is needed before it signs; the
	// replaced key's record should stay dkimKeepOld, then it may go.
	now := s.now()
	for _, k := range keys {
		switch {
		case k.State == store.DKIMPending:
			specs = append(specs, mailRecordSpec{kind: MailRecordDKIMNext, typ: "TXT", sub: k.Selector + "._domainkey", want: dkimRecord(k),
				note: say("dkim_next", "The new signature key. Once this record is visible, it signs the domain's mail instead of the current one; nothing else needs to be done.")})
		case k.State == store.DKIMRetired && k.RetiredAt != nil:
			until := k.RetiredAt.Add(dkimKeepOld)
			if now.Before(until) {
				specs = append(specs, mailRecordSpec{kind: MailRecordDKIMOld, typ: "TXT", sub: k.Selector + "._domainkey", want: dkimRecord(k), optional: true,
					note: say("dkim_old_keep", "The previous signature key. Keep this record until {date}, so mail signed with it before the change still checks out.", "date", until.UTC().Format(time.DateOnly))})
			} else {
				specs = append(specs, mailRecordSpec{kind: MailRecordDKIMOld, typ: "TXT", sub: k.Selector + "._domainkey", want: dkimRecord(k), optional: true, onlyIfFound: true,
					note: say("dkim_old_remove", "No longer used since {date}. You can remove this record.", "date", k.RetiredAt.UTC().Format(time.DateOnly))})
			}
		}
	}
	specs = append(specs,
		mailRecordSpec{kind: MailRecordDMARC, typ: "TXT", sub: "_dmarc", want: defaultDMARC},
		mailRecordSpec{kind: MailRecordSRVSubmissions, typ: "SRV", sub: "_submissions._tcp", want: "0 1 465 " + srvHost + ".", optional: true, target: srvHost},
		mailRecordSpec{kind: MailRecordSRVIMAPS, typ: "SRV", sub: "_imaps._tcp", want: "0 1 993 " + srvHost + ".", optional: true, target: srvHost},
		mailRecordSpec{kind: MailRecordAutoconfig, typ: "CNAME", sub: "autoconfig", want: host + ".", optional: true},
		mailRecordSpec{kind: MailRecordAutodiscover, typ: "CNAME", sub: "autodiscover", want: host + ".", optional: true},
	)
	if md.Active {
		specs = append(specs,
			mailRecordSpec{kind: MailRecordMTASTS, typ: "CNAME", sub: mtaSTSLabel, want: host + ".", optional: true},
			mailRecordSpec{kind: MailRecordMTASTSTXT, typ: "TXT", sub: "_mta-sts", want: mtaSTSRecord(md, s.mxHosts(host)), optional: true},
			mailRecordSpec{kind: MailRecordTLSRPT, typ: "TXT", sub: tlsRecordSub, want: tlsRPTRecord(host), optional: true},
		)
	}
	if md.ClientHost != "" && md.ClientHostRecord == ClientHostCNAME {
		specs = append(specs, mailRecordSpec{kind: MailRecordClientHost, typ: "CNAME", sub: strings.TrimSuffix(md.ClientHost, "."+domain), want: host + ".", optional: true})
	}
	if s.selfServiceProblem() == "" {
		specs = append(specs,
			mailRecordSpec{kind: MailRecordSRVCalDAV, typ: "SRV", sub: "_caldavs._tcp", want: "0 1 443 " + host + ".", optional: true},
			mailRecordSpec{kind: MailRecordTXTCalDAV, typ: "TXT", sub: "_caldavs._tcp", want: davPathTXT, optional: true},
			mailRecordSpec{kind: MailRecordSRVCardDAV, typ: "SRV", sub: "_carddavs._tcp", want: "0 1 443 " + host + ".", optional: true},
			mailRecordSpec{kind: MailRecordTXTCardDAV, typ: "TXT", sub: "_carddavs._tcp", want: davPathTXT, optional: true},
		)
	}
	return specs, nil
}

// davPathTXT tells calendar and contacts programs where to start on the
// mail host (RFC 6764 section 4).
const davPathTXT = "path=" + mailsetup.DAVPath

// hostSPFSpec is the SPF record of the mail host (relative to the mail
// host itself).
var hostSPFSpec = mailRecordSpec{kind: MailRecordHostSPF, typ: "TXT", sub: "@", want: defaultHostSPF}

// subName returns the full name of a name relative to the mail domain.
func subName(sub, domain string) string {
	if sub == "@" {
		return domain
	}
	return sub + "." + domain
}

// ---- judging records ----

// normalValues normalizes record values for comparison like they would be
// written; values that do not parse stay as they are.
func normalValues(typ string, values []string) []string {
	out := []string{}
	for _, v := range values {
		if typ == "MX" || typ == "SRV" || typ == "CNAME" {
			v = strings.ToLower(strings.Join(strings.Fields(v), " "))
			if v != "" && !strings.HasSuffix(v, ".") {
				v += "."
			}
		}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func isSPF(v string) bool {
	l := strings.ToLower(strings.TrimSpace(v))
	return l == "v=spf1" || strings.HasPrefix(l, "v=spf1 ")
}

func isDMARC(v string) bool {
	l := strings.ToLower(strings.TrimSpace(v))
	return strings.HasPrefix(l, "v=dmarc1") && (len(l) == 8 || l[8] == ';' || l[8] == ' ')
}

// spfMerge is the outcome of mergeSPF.
type spfMerge struct {
	value    string // the record to publish
	ok       bool   // the record already allows the domain's MX hosts
	conflict text   // why the record is not changed automatically
}

// mergeSPF inserts mech ("mx" for a mail domain, "a" for the mail host)
// after "v=spf1" of an existing SPF record, keeping everything else
// (qualifiers, includes, redirect=). A record that allows every server
// (+all, ?all), excludes what mech allows or would need more than 10 DNS
// lookups is a conflict: it is left to a person.
func mergeSPF(existing, mech string) spfMerge {
	terms := strings.Fields(existing)
	if len(terms) == 0 || !strings.EqualFold(terms[0], "v=spf1") {
		return spfMerge{value: existing, conflict: say("spf_invalid", "The entry that lists who may send for this name is not valid. Correct it at your DNS provider so it starts with the value shown here.")}
	}
	rest := terms[1:]
	lookups := 0
	has := false
	for _, t := range rest {
		l := strings.ToLower(t)
		q := byte('+')
		if l != "" && strings.ContainsRune("+-~?", rune(l[0])) {
			q, l = l[0], l[1:]
		}
		name := l
		if i := strings.IndexAny(name, ":/="); i >= 0 {
			name = name[:i]
		}
		eq := strings.Index(l, "=")
		isModifier := eq > 0 && !strings.ContainsAny(l[:eq], ":/")
		switch {
		case isModifier && name == "redirect":
			lookups++
		case isModifier:
		case name == "all" && q == '+':
			return spfMerge{value: existing, conflict: say("spf_plus_all", "The entry that lists who may send for this name allows every server on the internet, so it protects nothing. At your DNS provider, change its end from +all to -all or ~all.")}
		case name == "all" && q == '?':
			return spfMerge{value: existing, conflict: say("spf_neutral_all", "The entry that lists who may send for this name says nothing about other servers, so it protects nothing. At your DNS provider, change its end from ?all to -all or ~all.")}
		case name == mech || strings.Contains(mech, ":") && (l == mech || strings.HasPrefix(l, mech+"/")):
			// mech is "mx", "a", or "a:<mail host>" (incoming relays).
			lookups++
			bare := l == mech || strings.HasPrefix(l, mech+"/")
			if bare && q == '+' {
				has = true
			} else if bare {
				if mech == "a" || strings.HasPrefix(mech, "a:") {
					return spfMerge{value: existing, conflict: say("spf_forbids_server", "The entry that lists who may send for this name forbids the mail server itself ({part}). At your DNS provider, remove that part and use the value shown here.", "part", t)}
				}
				return spfMerge{value: existing, conflict: say("spf_forbids_mx", "The entry that lists who may send for this name forbids the domain's own mail servers ({part}). At your DNS provider, remove that part and use the value shown here.", "part", t)}
			}
		case name == "include" || name == "a" || name == "mx" || name == "ptr" || name == "exists":
			lookups++
		}
	}
	if has {
		return spfMerge{value: existing, ok: true}
	}
	if lookups+1 > maxSPFLookups {
		return spfMerge{value: existing, conflict: say("spf_too_many_lookups", "The entry that lists who may send for this name is too long for receivers to follow once this server is added ({count} look-ups, at most {max} are allowed). At your DNS provider, remove some include: parts and add {mechanism}.",
			"count", strconv.Itoa(lookups+1), "max", strconv.Itoa(maxSPFLookups), "mechanism", mech)}
	}
	return spfMerge{value: strings.Join(append([]string{"v=spf1", mech}, rest...), " ")}
}

func dkimEqual(a, b string) bool {
	strip := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r == ' ' || r == '\t' {
				return -1
			}
			return r
		}, strings.TrimSuffix(strings.TrimSpace(s), ";"))
	}
	return strip(a) == strip(b)
}

// srvPointsHere: every value is an SRV record for host and port.
func srvPointsHere(values []string, host string, port string) bool {
	if len(values) == 0 {
		return false
	}
	for _, v := range values {
		f := strings.Fields(v)
		if len(f) != 4 || f[2] != port || strings.ToLower(strings.TrimSuffix(f[3], ".")) != host {
			return false
		}
	}
	return true
}

// judgement is what a record's values mean for the mail domain.
type judgement struct {
	status string
	want   string
	note   text
	// values is the full record set to write for a change (only for
	// missing and different), others are the values that stay (TXT).
	values []string
	// keepOthers: other values of the record set are kept (TXT at @ and
	// _dmarc).
	keepOthers bool
}

// judge looks at the values found for a record (all values of the record
// set, normalized) and tells its status and the values to publish.
func judge(spec mailRecordSpec, host string, found []string) judgement {
	j := judgement{want: spec.want}
	switch spec.kind {
	case MailRecordMX:
		wanted := spec.mx
		if len(wanted) == 0 {
			wanted = []mxValue{{10, host}}
		}
		relayed := len(wanted) > 1 || wanted[0].host != host
		var values []string
		for _, m := range wanted {
			values = append(values, m.String())
		}
		var targets []string
		for _, v := range found {
			f := strings.Fields(v)
			if len(f) != 2 {
				continue
			}
			h := strings.ToLower(strings.TrimSuffix(f[1], "."))
			if h == "" {
				j.status, j.note = RecordDifferent, say("mx_null", "The domain says it receives no e-mail at all. At your DNS provider, replace this record with the value shown here so mail for the domain comes to this server.")
				j.values = values
				return j
			}
			targets = append(targets, h)
		}
		// Every wanted host must be there; others (an old relay) are
		// left to the person, as before.
		missing := false
		for _, m := range wanted {
			missing = missing || !slices.Contains(targets, m.host)
		}
		switch {
		case !missing:
			j.status = RecordOK
			return j
		case len(found) == 0:
			j.status, j.note = RecordMissing, say("mx_missing", "Other servers do not know yet that this server receives the domain's mail. Add this record at your DNS provider.")
		case relayed:
			j.status, j.note = RecordDifferent, say("mx_relay", "Mail for this domain goes to {hosts} now. At your DNS provider, set the records shown here, so mail arrives through the relay set in the settings.", "hosts", strings.Join(targets, ", "))
		default:
			j.status, j.note = RecordDifferent, say("mx_elsewhere", "Mail for this domain goes to {hosts} now. At your DNS provider, replace those records with the value shown here to move the domain's mail to this server.", "hosts", strings.Join(targets, ", "))
		}
		j.values = values
	case MailRecordSPF, MailRecordHostSPF:
		mech := "mx"
		if spec.mech != "" {
			mech = spec.mech
		}
		missing := say("spf_missing", "Receivers cannot tell yet that this server may send for the domain, so its mail may land in spam. Add this record at your DNS provider.")
		if spec.kind == MailRecordHostSPF {
			mech, missing = "a", say("host_spf_missing", "Receivers cannot tell yet that bounces and forwarded mail from this server are genuine. Add this record at your DNS provider.")
		}
		var spfs []string
		for _, v := range found {
			if isSPF(v) {
				spfs = append(spfs, v)
			}
		}
		j.keepOthers = true
		switch len(spfs) {
		case 0:
			j.status, j.note = RecordMissing, missing
			j.values = []string{spec.want}
		case 1:
			m := mergeSPF(spfs[0], mech)
			j.want = m.value
			switch {
			case m.conflict.en != "":
				j.status, j.note = RecordConflict, m.conflict
			case m.ok:
				j.status = RecordOK
			default:
				j.status, j.note = RecordDifferent, say("spf_without_server", "The entry that lists who may send for this name does not include this server yet. At your DNS provider, change it to the value shown here (only {mechanism} is added after v=spf1).", "mechanism", mech)
				j.values = []string{m.value}
			}
		default:
			j.want = ""
			j.status, j.note = RecordConflict, say("spf_several", "There are several entries that list who may send for this name, so receivers ignore them all. At your DNS provider, merge them into one and include {mechanism}.", "mechanism", mech)
		}
	case MailRecordDKIM, MailRecordDKIMNext, MailRecordDKIMOld:
		switch {
		case len(found) == 1 && dkimEqual(found[0], spec.want):
			j.status = RecordOK
		case len(found) == 0:
			j.status, j.note = RecordMissing, say("dkim_missing", "Receivers cannot check the signature of mail sent from this domain yet. Add this record at your DNS provider.")
		case len(found) > 1:
			j.status, j.note = RecordDifferent, say("dkim_several", "There are several values at this name. At your DNS provider, keep only the value shown here.")
		default:
			j.status, j.note = RecordDifferent, say("dkim_different", "A different signature key is published at this name. At your DNS provider, replace it with the value shown here.")
		}
		if j.status != RecordOK {
			j.values = []string{spec.want}
		}
	case MailRecordMTASTSTXT:
		var sts []string
		for _, v := range found {
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(v)), "v=stsv1") {
				sts = append(sts, v)
			}
		}
		j.keepOthers = true
		switch {
		case len(sts) == 1 && dkimEqual(sts[0], spec.want):
			j.status = RecordOK
		case len(sts) == 0:
			j.status, j.note = RecordMissing, say("mta_sts_txt_missing", "Tells sending servers that the domain's mail must arrive encrypted. Add this record, together with the name for the policy, at your DNS provider.")
		default:
			j.status, j.note = RecordDifferent, say("mta_sts_txt_changed", "The policy changed, so its id did too: replace the value at your DNS provider, so senders fetch the new policy.")
		}
		if j.status != RecordOK {
			j.values = []string{spec.want}
		}
	case MailRecordTLSRPT:
		var rpt []string
		for _, v := range found {
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(v)), "v=tlsrptv1") {
				rpt = append(rpt, v)
			}
		}
		j.keepOthers = true
		ours := strings.ToLower(strings.TrimPrefix(spec.want, "v=TLSRPTv1; rua="))
		switch {
		case len(rpt) == 1 && strings.Contains(strings.ToLower(rpt[0]), ours):
			j.status = RecordOK
		case len(rpt) == 0:
			j.status, j.note = RecordMissing, say("tls_rpt_missing", "Recommended: sending servers report to this server when they cannot deliver encrypted, so you hear about it. Add this record at your DNS provider.")
		case len(rpt) > 1:
			j.status, j.note = RecordDifferent, say("tls_rpt_several", "There are several report records at this name; senders ignore them all. At your DNS provider, keep only the value shown here.")
		default:
			j.status, j.note = RecordDifferent, say("tls_rpt_elsewhere", "Reports go somewhere else, so this server does not see them. Replace the value at your DNS provider, or add {address} to its list of addresses.", "address", ours)
		}
		if j.status != RecordOK {
			j.values = []string{spec.want}
		}
	case MailRecordDMARC:
		var dmarcs []string
		for _, v := range found {
			if isDMARC(v) {
				dmarcs = append(dmarcs, v)
			}
		}
		j.keepOthers = true
		switch len(dmarcs) {
		case 0:
			j.status, j.note = RecordMissing, say("dmarc_missing", "Receivers have no instructions for mail that fails the checks. The suggested value only asks them to report and changes nothing about delivery. Add it at your DNS provider.")
			j.values = []string{spec.want}
		case 1:
			j.want = dmarcs[0]
			j.status = RecordOK
			if !strings.EqualFold(strings.TrimSpace(dmarcs[0]), defaultDMARC) {
				j.note = say("dmarc_own", "Instructions for receivers are already published; keep them as they are.")
			}
		default:
			j.want = ""
			j.status, j.note = RecordConflict, say("dmarc_several", "There are several sets of instructions for receivers, so they ignore all of them. At your DNS provider, keep only one.")
		}
	case MailRecordSRVSubmissions, MailRecordSRVIMAPS, MailRecordSRVCalDAV, MailRecordSRVCardDAV:
		port := "465"
		missing := say("srv_mail_missing", "Mail programs use this record to find the server by themselves. Add it at your DNS provider.")
		elsewhere := say("srv_mail_elsewhere", "This record points mail programs to another server. At your DNS provider, change it to the value shown here.")
		switch spec.kind {
		case MailRecordSRVIMAPS:
			port = "993"
		case MailRecordSRVCalDAV, MailRecordSRVCardDAV:
			port = "443"
			missing = say("srv_dav_missing", "Calendar and contacts programs use this record to find the server by themselves. Add it at your DNS provider.")
			elsewhere = say("srv_dav_elsewhere", "This record points calendar and contacts programs to another server. At your DNS provider, change it to the value shown here.")
		}
		switch {
		case srvPointsHere(found, host, port) || (spec.target != "" && srvPointsHere(found, spec.target, port)):
			j.status = RecordOK
		case len(found) == 0:
			j.status, j.note = RecordMissing, missing
		default:
			j.status, j.note = RecordDifferent, elsewhere
		}
		if j.status != RecordOK {
			j.values = []string{spec.want}
		}
	case MailRecordTXTCalDAV, MailRecordTXTCardDAV:
		switch {
		case len(found) == 1 && strings.TrimSpace(found[0]) == spec.want:
			j.status = RecordOK
		case len(found) == 0:
			j.status, j.note = RecordMissing, say("dav_txt_missing", "Calendar and contacts programs read here where on the server to start.")
		default:
			j.status, j.note = RecordDifferent, say("dav_txt_different", "This record sends calendar and contacts programs elsewhere on the server. At your DNS provider, change it to the value shown here.")
		}
		if j.status != RecordOK {
			j.values = []string{spec.want}
		}
	}
	return j
}

// ---- looking records up ----

// noMailLookups fails every TXT and SRV lookup; used when the resolver
// cannot do them (tests), so nothing goes to the network.
type noMailLookups struct{}

func (noMailLookups) LookupTXT(context.Context, string) ([]string, error) {
	return nil, errors.New("no TXT resolver configured")
}

func (noMailLookups) LookupSRV(context.Context, string, string, string) (string, []*net.SRV, error) {
	return "", nil, errors.New("no SRV resolver configured")
}

type txtSRVResolver interface {
	dns.TXTResolver
	dns.SRVResolver
}

func (s *Service) txtSRV() txtSRVResolver {
	if r, ok := s.resolver.(txtSRVResolver); ok {
		return r
	}
	return noMailLookups{}
}

// lookupRecord asks the authoritative nameservers for the values of one
// record; a name without such records gives no values and no error.
func (s *Service) lookupRecord(ctx context.Context, spec mailRecordSpec, domain string) ([]string, error) {
	full := subName(spec.sub, domain)
	var out []string
	var err error
	switch spec.typ {
	case "MX":
		var mx []*net.MX
		mx, err = s.mx.LookupMX(ctx, full)
		for _, m := range mx {
			out = append(out, fmt.Sprintf("%d %s", m.Pref, strings.ToLower(strings.TrimSuffix(m.Host, "."))+"."))
		}
	case "TXT":
		out, err = s.txtSRV().LookupTXT(ctx, full)
	case "SRV":
		var srv []*net.SRV
		_, srv, err = s.txtSRV().LookupSRV(ctx, "", "", full)
		for _, r := range srv {
			out = append(out, fmt.Sprintf("%d %d %d %s", r.Priority, r.Weight, r.Port, strings.ToLower(strings.TrimSuffix(r.Target, "."))+"."))
		}
	}
	var de *net.DNSError
	if errors.As(err, &de) && de.IsNotFound {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	return normalValues(spec.typ, out), nil
}

func (s *Service) mailHostOrConflict() (string, error) {
	host := s.MailHost()
	if host == "" {
		return "", coded(Conflict, "server_name_needed", "set the mail server name in Settings first")
	}
	return host, nil
}

// MailRecords lists the DNS records the mail domain needs and how they
// stand at the authoritative nameservers right now.
func (s *Service) MailRecords(ctx context.Context, a Actor, domain string) (MailRecords, error) {
	md, err := s.visibleMailDomain(ctx, a, domain)
	if err != nil {
		return MailRecords{}, err
	}
	host, err := s.mailHostOrConflict()
	if err != nil {
		return MailRecords{}, err
	}
	if a.administers() && md.Active {
		// A new key whose record is visible now signs before the list is
		// made, so it shows the state after the change.
		if _, err := s.finishDKIMKeyChange(ctx, md.Domain, true); err != nil {
			return MailRecords{}, storeError(err)
		}
	}
	specs, err := s.mailRecordSpecs(ctx, md, host)
	if err != nil {
		return MailRecords{}, err
	}
	lctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	ips := s.effectiveServerIPs()

	// Where the names for setting up mail programs should lead: the
	// server's addresses, else wherever the mail host points now.
	var hostIPs []netip.Addr
	var hostErr error
	if len(ips) == 0 {
		hostIPs, hostErr = s.resolver.LookupNetIP(lctx, "ip", host)
		for i, ip := range hostIPs {
			hostIPs[i] = ip.Unmap().WithZone("")
		}
	}
	setupTarget := ips
	if len(setupTarget) == 0 {
		setupTarget = hostIPs
	}

	type looked struct {
		found []string
		err   error
		check dns.Check // for the names that set up mail programs
	}
	res := make([]looked, len(specs))
	var wg sync.WaitGroup
	for i, spec := range specs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if spec.typ == "CNAME" {
				if len(setupTarget) > 0 {
					res[i].check = dns.CheckDomain(lctx, s.resolver, subName(spec.sub, md.Domain), setupTarget)
				}
				return
			}
			f, err := s.lookupRecord(lctx, spec, md.Domain)
			res[i] = looked{found: f, err: err}
		}()
	}
	var hostRecords, ownRecords []MailRecord
	if md.ClientHost != "" && md.ClientHostRecord == ClientHostAddress {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ownRecords = s.clientHostAddrRecords(lctx, md, ips)
		}()
	}
	var ptr MailHealthCheck
	wg.Add(1)
	go func() {
		defer wg.Done()
		hostRecords = s.mailHostRecords(lctx, host, ips)
		ptr = s.healthPTR(lctx, host)
		ptr.ID = HealthPTR
		if ptr.Found == nil {
			ptr.Found = []string{}
		}
		if ptr.Expected == nil {
			ptr.Expected = []string{}
		}
	}()
	wg.Wait()
	if ctx.Err() != nil {
		return MailRecords{}, newError(Internal, ctx.Err())
	}

	out := MailRecords{Domain: md.Domain, MailHost: host, Records: []MailRecord{}, PTR: ptr, ApplyNote: applyNote}
	for i, spec := range specs {
		full := subName(spec.sub, md.Domain)
		r := MailRecord{Kind: spec.kind, Type: spec.typ, Name: spec.sub, FQDN: full, Want: spec.want, TTL: recordTTL, Found: []string{}, Optional: spec.optional}
		if spec.typ == "CNAME" {
			c := res[i].check
			status, note := judgeSetupName(c, len(setupTarget) > 0, hostErr)
			r.Status = status
			r.setNote(note)
			if spec.kind == MailRecordMTASTS {
				switch {
				case r.Status == RecordMissing:
					r.setNote(say("mta_sts_name_missing", "Recommended: sending servers fetch the domain's encryption policy from this name. Add it together with the policy's id below."))
				case r.Status == RecordDifferent && r.Note != cloudflareSetupNote.en:
					r.setNote(say("mta_sts_name_elsewhere", "This name points to another server, so senders cannot fetch the domain's policy from this one. Point it to the mail server's name."))
				}
			}
			if spec.kind == MailRecordClientHost {
				switch {
				case r.Status == RecordMissing:
					r.setNote(say("client_host_missing", "The domain's mail programs will connect to this name. Add this record at your DNS provider."))
				case r.Status == RecordDifferent && r.Note != cloudflareSetupNote.en:
					r.setNote(say("client_host_elsewhere", "This name points to another server. Point it to the mail server's name."))
				}
			}
			r.Found = nonNil(c.Found)
			out.Records = append(out.Records, r)
			continue
		}
		if res[i].err != nil {
			r.Status = RecordUnknown
			r.setNote(say("lookup_failed", "The record could not be looked up at the domain's nameservers; try again in a moment."))
		} else {
			j := judge(spec, host, res[i].found)
			// Other values at the same name (site verifications and the
			// like) do not concern this row.
			r.Found = keptValues(spec, res[i].found)
			r.Status, r.Want = j.status, j.want
			r.setNote(j.note)
		}
		if spec.onlyIfFound && r.Status == RecordMissing {
			continue
		}
		if spec.note.en != "" {
			r.setNote(spec.note)
		}
		r.Status = answeredStatus(r.Status)
		if spec.typ == "TXT" && len(r.Want) > maxTXTString && r.Status != RecordOK {
			r.setNote(text{en: r.Note, words: r.NoteWords}.also(say("txt_split", "The value is longer than {max} characters; if your DNS provider asks for it, split it into several quoted parts of at most {max} characters each, written one after the other.", "max", strconv.Itoa(maxTXTString))))
		}
		out.Records = append(out.Records, r)
	}
	out.Records = append(out.Records, ownRecords...)
	out.Records = append(out.Records, hostRecords...)
	out.ZoneFile = zoneFileOf(out)
	out.AgentInstructions = agentInstructionsOf(out)
	return out, nil
}

// answeredStatus maps the states of judge to the ones answered.
func answeredStatus(st string) string {
	if st == RecordConflict {
		return RecordDifferent
	}
	return st
}

// mailHostRecords are the records of the mail host itself: its addresses
// and its SPF record.
func (s *Service) mailHostRecords(ctx context.Context, host string, ips []netip.Addr) []MailRecord {
	var out []MailRecord
	var v4, v6 []string
	for _, ip := range ips {
		if ip.Is4() {
			v4 = append(v4, ip.String())
		} else {
			v6 = append(v6, ip.String())
		}
	}
	var addrs []netip.Addr
	addrs, addrErr := s.resolver.LookupNetIP(ctx, "ip", host)
	var found4, found6 []string
	for _, a := range addrs {
		a = a.Unmap().WithZone("")
		if a.Is4() {
			found4 = appendNew(found4, a.String())
		} else {
			found6 = appendNew(found6, a.String())
		}
	}
	var de *net.DNSError
	notFound := errors.As(addrErr, &de) && de.IsNotFound
	addrRecord := func(kind, typ string, want, found []string, required bool) MailRecord {
		slices.Sort(want)
		slices.Sort(found)
		// A record of a kind the server has no address of must go: it sends
		// mail and programs elsewhere, so it is not optional then.
		stray := len(ips) > 0 && len(want) == 0 && len(found) > 0
		r := MailRecord{Kind: kind, Type: typ, Name: host, FQDN: host, Want: strings.Join(want, ", "), TTL: recordTTL,
			Found: nonNil(found), Optional: !required && !stray}
		switch {
		case addrErr != nil && !notFound:
			r.Status = RecordUnknown
			r.setNote(say("host_lookup_failed", "The address of the mail server could not be looked up; try again in a moment."))
		case dns.AnyCloudflareProxy(found):
			// Known wrong even without the server's addresses.
			if len(ips) == 0 {
				r.Status = RecordUnknown
			} else {
				r.Status = RecordDifferent
			}
			r.setNote(cloudflareMailHostNote)
			if stray {
				r.setNote(cloudflareStrayNote)
			}
		case len(ips) == 0:
			r.Status = RecordUnknown
			r.setNote(say("host_addresses_unset", "The server's public addresses are not set, so it cannot be told what to enter here. Enter them in the settings."))
			if len(found) > 0 {
				r.setNote(say("host_points_unchecked", "The mail server's name points to {addresses}. Enter the server's public addresses in the settings to check that this is right.", "addresses", strings.Join(found, ", ")))
			}
		case len(want) == 0 && len(found) == 0:
			r.Status = RecordOK
		case len(want) == 0:
			r.Status = RecordDifferent
			r.setNote(say("address_kind_stray", "The server has no address of this kind; remove this record so mail programs do not try an address that does not lead here."))
		case slices.Equal(want, found):
			r.Status = RecordOK
		case len(found) == 0:
			r.Status = RecordMissing
			r.setNote(say("host_address_missing", "Mail programs and other mail servers find this server by this name."))
		default:
			r.Status = RecordDifferent
			r.setNote(say("host_points_elsewhere", "The mail server's name points to {addresses}; it must point to this server.", "addresses", strings.Join(found, ", ")))
		}
		return r
	}
	a := addrRecord(MailRecordHostA, "A", v4, found4, len(v6) == 0 || len(v4) > 0)
	aaaa := addrRecord(MailRecordHostAAAA, "AAAA", v6, found6, len(v6) > 0)
	if len(ips) > 0 && len(v4) == 0 && len(found4) == 0 {
		a.Optional = true
	}
	if len(ips) == 0 || len(v6) > 0 || len(found6) > 0 {
		out = append(out, a, aaaa)
	} else {
		out = append(out, a)
	}
	spf := MailRecord{Kind: MailRecordHostSPF, Type: "TXT", Name: host, FQDN: host, Want: hostSPFSpec.want, TTL: recordTTL, Found: []string{}}
	found, err := s.lookupRecord(ctx, hostSPFSpec, host)
	if err != nil {
		spf.Status = RecordUnknown
		spf.setNote(say("host_spf_lookup_failed", "The record could not be looked up at the nameservers; try again in a moment."))
	} else {
		j := judge(hostSPFSpec, host, found)
		spf.Found = keptValues(hostSPFSpec, found)
		spf.Status, spf.Want = answeredStatus(j.status), j.want
		spf.setNote(j.note)
	}
	return append(out, spf)
}

func appendNew(list []string, v string) []string {
	if slices.Contains(list, v) {
		return list
	}
	return append(list, v)
}

// Notes for names that answer with the addresses of Cloudflare's proxy
// ("Proxied", the orange cloud): it passes only web pages, so mail and mail
// programs never reach the server, and where the name leads cannot be seen.
var (
	cloudflareMailHostNote = say("cloudflare_mail_host", "This name goes through Cloudflare's proxy, which passes only web pages, not mail: other mail servers and mail programs cannot reach this server. At Cloudflare, set this record to \"DNS only\" (grey cloud) with the server's address.")
	cloudflareStrayNote    = say("cloudflare_stray", "This name goes through Cloudflare's proxy, which passes only web pages, not mail. The server has no address of this kind: at Cloudflare, remove this record so other mail servers and mail programs use the server's other address.")
	cloudflareSetupNote    = say("cloudflare_setup", "This name goes through Cloudflare's proxy, so it cannot be checked where it leads, and mail programs may not find their settings. At Cloudflare, set this record to \"DNS only\" (grey cloud).")
)

// judgeSetupName judges an optional name for setting up mail programs by
// where it leads: a CNAME to the mail host and A/AAAA records with the
// server's addresses both end at this server.
func judgeSetupName(c dns.Check, haveTarget bool, hostErr error) (string, text) {
	switch {
	case !haveTarget:
		if hostErr != nil {
			return RecordUnknown, say("setup_name_host_unknown", "The mail server's name has no address yet, so it cannot be checked where this name points.")
		}
		return RecordUnknown, say("setup_name_addresses_unset", "The server's addresses are not set in the settings, so it cannot be checked where this name points.")
	case c.State == dns.PointsHere:
		return RecordOK, text{}
	case c.State == dns.NoRecord:
		return RecordMissing, say("setup_name_missing", "Recommended: mail programs such as Thunderbird and Outlook look up this name to set themselves up with just the address and password.")
	case c.State == dns.PointsElsewhere && dns.AnyCloudflareProxy(c.Found):
		return RecordDifferent, cloudflareSetupNote
	case c.State == dns.PointsElsewhere:
		return RecordDifferent, say("setup_name_elsewhere", "This name points to another server, so mail programs that look here are not set up for this one. Point it to the mail server's name.")
	}
	return RecordUnknown, say("lookup_failed", "The record could not be looked up at the domain's nameservers; try again in a moment.")
}

// keptValues are the values of a record set that concern the record (for
// TXT at @ only the SPF value).
func keptValues(spec mailRecordSpec, values []string) []string {
	out := []string{}
	for _, v := range values {
		switch spec.kind {
		case MailRecordSPF, MailRecordHostSPF:
			if !isSPF(v) {
				continue
			}
		case MailRecordDMARC:
			if !isDMARC(v) {
				continue
			}
		}
		out = append(out, v)
	}
	return out
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// clientHostAddrRecords are the A and AAAA records of a domain's own name
// for mail programs that points here by address: exactly the server's
// addresses. They must be changed when the server's addresses change; the
// list then shows them as different.
func (s *Service) clientHostAddrRecords(ctx context.Context, md store.MailDomain, ips []netip.Addr) []MailRecord {
	name := md.ClientHost
	sub := strings.TrimSuffix(name, "."+md.Domain)
	var want4, want6, found4, found6 []string
	for _, ip := range ips {
		if ip.Is4() {
			want4 = append(want4, ip.String())
		} else {
			want6 = append(want6, ip.String())
		}
	}
	addrs, err := s.resolver.LookupNetIP(ctx, "ip", name)
	for _, a := range addrs {
		a = a.Unmap().WithZone("")
		if a.Is4() {
			found4 = appendNew(found4, a.String())
		} else {
			found6 = appendNew(found6, a.String())
		}
	}
	var de *net.DNSError
	failed := err != nil && !(errors.As(err, &de) && de.IsNotFound)
	row := func(kind, typ string, want, found []string) (MailRecord, bool) {
		slices.Sort(want)
		slices.Sort(found)
		r := MailRecord{Kind: kind, Type: typ, Name: sub, FQDN: name, Want: strings.Join(want, ", "), TTL: recordTTL,
			Found: nonNil(found), Optional: true}
		switch {
		case failed:
			r.Status = RecordUnknown
			r.setNote(say("name_lookup_failed", "The name could not be looked up; try again in a moment."))
		case dns.AnyCloudflareProxy(found):
			r.Status = RecordDifferent
			r.setNote(cloudflareSetupNote)
		case len(ips) == 0:
			r.Status = RecordUnknown
			r.setNote(say("client_host_addresses_unset", "The server's addresses are not set in the settings, so it cannot be told what to enter here."))
		case len(want) == 0 && len(found) == 0:
			return r, false // nothing of this kind on either side
		case len(want) == 0:
			r.Status = RecordDifferent
			r.setNote(say("address_kind_stray", "The server has no address of this kind; remove this record so mail programs do not try an address that does not lead here."))
		case slices.Equal(want, found):
			r.Status = RecordOK
		case len(found) == 0:
			r.Status = RecordMissing
			r.setNote(say("client_host_missing", "The domain's mail programs will connect to this name. Add this record at your DNS provider."))
		default:
			r.Status = RecordDifferent
			r.setNote(say("client_host_points_elsewhere", "This name points to {addresses}, not to the server's addresses. Change it at your DNS provider; it needs changing whenever the server's addresses change.", "addresses", strings.Join(found, ", ")))
		}
		return r, true
	}
	var out []MailRecord
	if r, ok := row(MailRecordClientHostA, "A", want4, found4); ok {
		out = append(out, r)
	}
	if r, ok := row(MailRecordClientHostAAAA, "AAAA", want6, found6); ok {
		out = append(out, r)
	}
	return out
}
