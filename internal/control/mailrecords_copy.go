package control

import (
	"fmt"
	"strings"

	"github.com/ownlabs-dev/ownmail/internal/dns"
)

// Two ways to hand the records that still need a change to a DNS provider
// in one go, besides copying them one by one: a zone file (RFC 1035 master
// file) for providers that import one, and instructions for an AI agent
// that has access to the provider's API or to a DNS-as-code repository.
// Both hold only records that are missing or different; records in place
// are left out. They are built from the answer of MailRecords, so they
// show exactly what the list shows.
//
// What goes where:
//
//   - missing, or different with a value to enter: an entry in the zone
//     file (with a comment naming what it replaces) and a step for the
//     agent ("add" or "replace");
//   - different without a fix OwnMail can write (several SPF or DMARC
//     records, an SPF record that would break, a stray address record to
//     remove): only a comment in the zone file; the agent is told to
//     remove the stray address record, and to leave the rest to a person;
//   - unknown (the lookup failed): left out of the zone file; the agent
//     is told to check it first;
//   - optional records (for setting up mail programs) are included, marked
//     as recommended;
//   - records outside the domain's zone (a mail host under another domain)
//     are only comments in the zone file, since its import would refuse
//     them.

// recordAction is what has to happen to one record.
type recordAction int

const (
	actionNone    recordAction = iota
	actionAdd                  // missing: add the value
	actionReplace              // different: replace what is there with the value
	actionRemove               // different, nothing to enter: remove what is there
	actionPerson               // different, but a person has to decide
	actionCheck                // unknown: could not be looked up
)

func actionOf(r MailRecord) recordAction {
	switch r.Status {
	case RecordMissing:
		if r.Want == "" {
			return actionPerson
		}
		return actionAdd
	case RecordDifferent:
		switch {
		case r.Want == "" && (r.Type == "A" || r.Type == "AAAA"):
			return actionRemove
		case r.Want == "":
			return actionPerson
		// An SPF or DMARC record that is answered as it is but marked
		// different is one OwnMail does not change by itself (it would
		// allow everyone, forbid this server, or need too many lookups).
		case (r.Kind == MailRecordSPF || r.Kind == MailRecordHostSPF || r.Kind == MailRecordDMARC) && containsFold(r.Found, r.Want):
			return actionPerson
		}
		return actionReplace
	case RecordUnknown:
		return actionCheck
	}
	return actionNone
}

func containsFold(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(strings.TrimSpace(x), strings.TrimSpace(v)) {
			return true
		}
	}
	return false
}

// wantValues splits the value to enter into the values of the record set
// (the mail host's addresses and the MX records of incoming relays are
// joined with ", ").
func wantValues(r MailRecord) []string {
	if r.Type == "A" || r.Type == "AAAA" || r.Type == "MX" {
		var out []string
		for _, v := range strings.Split(r.Want, ",") {
			if v = strings.TrimSpace(v); v != "" {
				out = append(out, v)
			}
		}
		return out
	}
	return []string{r.Want}
}

// recordsToChange are the records that need something done, in the order
// of the list: needed ones first, then the optional ones.
func recordsToChange(rs MailRecords) []MailRecord {
	var needed, optional []MailRecord
	for _, r := range rs.Records {
		if actionOf(r) == actionNone {
			continue
		}
		if r.Optional {
			optional = append(optional, r)
		} else {
			needed = append(needed, r)
		}
	}
	return append(needed, optional...)
}

// ---- zone file ----

// txtStrings writes a TXT value as quoted character strings of at most 255
// bytes each (RFC 1035 sections 3.3 and 5.1), escaping quotes, backslashes
// and bytes that are not printable ASCII.
func txtStrings(v string) string {
	if v == "" {
		return `""`
	}
	var parts []string
	for len(v) > 0 {
		n := min(len(v), maxTXTString)
		parts = append(parts, quoteZoneString(v[:n]))
		v = v[n:]
	}
	return strings.Join(parts, " ")
}

func quoteZoneString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < 0x20 || c > 0x7e:
			fmt.Fprintf(&b, "\\%03d", c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// zoneName is the name of a record relative to the zone of domain ("@" for
// the domain itself), and whether it lies in that zone at all.
func zoneName(fqdn, domain string) (string, bool) {
	fqdn = strings.TrimSuffix(strings.ToLower(fqdn), ".")
	domain = strings.TrimSuffix(strings.ToLower(domain), ".")
	switch {
	case fqdn == domain:
		return "@", true
	case strings.HasSuffix(fqdn, "."+domain):
		return strings.TrimSuffix(fqdn, "."+domain), true
	}
	return fqdn + ".", false
}

func zoneData(typ, value string) string {
	if typ == "TXT" {
		return txtStrings(value)
	}
	return value
}

func zoneLine(name string, ttl int, typ, data string) string {
	return fmt.Sprintf("%-24s %d IN %-5s %s", name, ttl, typ, data)
}

// zoneFileOf is the records that are missing or different as a zone file
// (RFC 1035 master file) for DNS providers that import one, or "" when no
// record needs to be entered.
func zoneFileOf(rs MailRecords) string {
	var entries, comments []string
	optionalStarted := false
	for _, r := range recordsToChange(rs) {
		act := actionOf(r)
		name, inZone := zoneName(r.FQDN, rs.Domain)
		switch act {
		case actionAdd, actionReplace:
		case actionRemove:
			comments = append(comments, fmt.Sprintf("; Remove by hand: %s %s %s", name, r.Type, strings.Join(r.Found, ", ")))
			continue
		case actionPerson:
			comments = append(comments, fmt.Sprintf("; Needs a decision at your DNS provider: %s %s (%s)", name, r.Type, recordPurposeText(r.Kind)))
			continue
		default: // could not be checked
			continue
		}
		var block []string
		if r.Optional && !optionalStarted {
			optionalStarted = true
			if len(entries) > 0 {
				block = append(block, "")
			}
			block = append(block, "; Optional: for setting up mail, calendar and contacts programs")
		}
		block = append(block, "; "+recordPurposeText(r.Kind))
		if act == actionReplace && len(r.Found) > 0 {
			block = append(block, fmt.Sprintf("; Replaces what is there now: %s", strings.Join(r.Found, ", ")))
		}
		if dns.AnyCloudflareProxy(r.Found) {
			block = append(block, `; At Cloudflare, set this record to "DNS only" (not proxied).`)
		}
		for _, v := range wantValues(r) {
			line := zoneLine(name, r.TTL, r.Type, zoneData(r.Type, v))
			if !inZone {
				line = "; " + line
			}
			block = append(block, line)
		}
		if !inZone {
			block = append(block, fmt.Sprintf("; This name belongs to another zone: enter it where the DNS of %s is managed.", strings.TrimSuffix(name, ".")))
		}
		entries = append(entries, block...)
	}
	if len(entries) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "; Mail records of %s for the mail server %s.\n", rs.Domain, rs.MailHost)
	b.WriteString("; Only records that are missing or different are listed. Import them as additional\n")
	b.WriteString("; records: some DNS providers replace the whole zone with an imported file.\n")
	fmt.Fprintf(&b, "$ORIGIN %s.\n\n", strings.TrimSuffix(rs.Domain, "."))
	for _, l := range entries {
		b.WriteString(l)
		b.WriteByte('\n')
	}
	if len(comments) > 0 {
		b.WriteByte('\n')
		for _, l := range comments {
			b.WriteString(l)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// recordPurposeText names a record by what it does (as in the list).
func recordPurposeText(kind string) string {
	switch kind {
	case MailRecordMX:
		return "MX: where mail for the domain is delivered"
	case MailRecordSPF:
		return "SPF: which servers may send mail for the domain"
	case MailRecordDKIM:
		return "DKIM: the key that signs mail from the domain"
	case MailRecordDKIMNext:
		return "DKIM: the new key that will sign mail from the domain"
	case MailRecordDKIMOld:
		return "DKIM: the previous key, still needed for a few days"
	case MailRecordDMARC:
		return "DMARC: what receivers do with mail that fails the checks"
	case MailRecordMTASTS:
		return "MTA-STS: where sending servers fetch the domain's encryption policy"
	case MailRecordMTASTSTXT:
		return "MTA-STS: the id of the domain's encryption policy"
	case MailRecordTLSRPT:
		return "TLS-RPT: where sending servers report problems with encrypted delivery"
	case MailRecordSRVSubmissions:
		return "where mail programs send mail"
	case MailRecordSRVIMAPS:
		return "where mail programs read mail"
	case MailRecordAutoconfig:
		return "settings for Thunderbird and other mail programs"
	case MailRecordAutodiscover:
		return "settings for Outlook and other mail programs"
	case MailRecordSRVCalDAV, MailRecordTXTCalDAV:
		return "where calendar programs find the server"
	case MailRecordSRVCardDAV, MailRecordTXTCardDAV:
		return "where contacts programs find the server"
	case MailRecordHostA, MailRecordHostAAAA:
		return "the address of the mail server"
	case MailRecordHostSPF:
		return "SPF of the mail server's own name, for bounces and forwarded mail"
	}
	return kind
}

// ---- instructions for an AI agent ----

// agentInstructionsOf is a ready-made instruction for an AI agent with
// access to the domain's DNS (a provider's API, a DNS-as-code repository)
// to enter the records that are missing or different, or "" when every
// record is in place.
func agentInstructionsOf(rs MailRecords) string {
	records := recordsToChange(rs)
	if len(records) == 0 {
		return ""
	}
	domain := strings.TrimSuffix(rs.Domain, ".")
	var b strings.Builder
	fmt.Fprintf(&b, "Set up the DNS records for e-mail of the domain %s at its DNS provider.\n\n", domain)
	fmt.Fprintf(&b, "The mail server is %s. Its mail software checked the domain's records at the authoritative nameservers; the records below are missing or have a different value. Records that are already right are not listed.\n\n", rs.MailHost)

	b.WriteString("Rules:\n")
	b.WriteString("- Add or change only the records listed here. Never delete or change any other record of the zone.\n")
	b.WriteString("- \"Replace\" means: at that name, remove only the values listed under \"There now\" (for a CNAME these are the addresses the name has now, which a CNAME cannot sit next to), then add the new value. Leave every other value alone.\n")
	b.WriteString("- There may be only one SPF record (a TXT value starting with v=spf1) per name. If one exists, change it to the new value; never add a second one. Other TXT values at the same name (site verifications and the like) stay.\n")
	fmt.Fprintf(&b, "- A TXT value longer than %d characters is written as several quoted strings of at most %d characters each, one after the other in the same record (\"first part\" \"second part\"). Some providers split it themselves; follow what yours expects, and never create several records from one value.\n", maxTXTString, maxTXTString)
	b.WriteString("- Names are given in full. Many providers want them relative to the zone (\"@\" for the zone itself).\n")
	b.WriteString("- Values that end in a dot are full host names; keep the dot where the provider accepts it.\n")
	b.WriteString("- If the zone is on Cloudflare, every record listed here must be \"DNS only\" (not proxied).\n")
	b.WriteString("- Use the cache time (TTL) given, unless the provider requires another one.\n")
	b.WriteString("- If something does not fit these rules, stop and ask instead of guessing.\n")

	var steps, optional, person, check []MailRecord
	for _, r := range records {
		switch actionOf(r) {
		case actionPerson:
			person = append(person, r)
		case actionCheck:
			check = append(check, r)
		default:
			if r.Optional {
				optional = append(optional, r)
			} else {
				steps = append(steps, r)
			}
		}
	}
	n := 0
	writeSteps := func(title string, list []MailRecord) {
		if len(list) == 0 {
			return
		}
		fmt.Fprintf(&b, "\n%s\n", title)
		for _, r := range list {
			n++
			writeAgentStep(&b, n, r, domain)
		}
	}
	writeSteps("Records mail needs:", steps)
	writeSteps("Recommended, optional (they let mail, calendar and contacts programs set themselves up; mail works without them):", optional)
	if len(person) > 0 {
		b.WriteString("\nNeeds a decision by a person (do not change these on your own; report them):\n")
		for _, r := range person {
			fmt.Fprintf(&b, "- %s %s (%s)\n", r.Type, fqdnDot(r.FQDN), recordPurposeText(r.Kind))
			if len(r.Found) > 0 {
				fmt.Fprintf(&b, "  There now: %s\n", strings.Join(r.Found, " | "))
			}
			if r.Note != "" {
				fmt.Fprintf(&b, "  Why: %s\n", r.Note)
			}
		}
	}
	if len(check) > 0 {
		b.WriteString("\nCould not be checked (the lookup failed; look at them first and add or change them only if they are missing or different):\n")
		for _, r := range check {
			if r.Want != "" {
				fmt.Fprintf(&b, "- %s %s: %s (TTL %d)\n", r.Type, fqdnDot(r.FQDN), r.Want, r.TTL)
			} else {
				fmt.Fprintf(&b, "- %s %s\n", r.Type, fqdnDot(r.FQDN))
			}
			if r.Note != "" {
				fmt.Fprintf(&b, "  Why: %s\n", r.Note)
			}
		}
	}

	b.WriteString("\nCheck the result:\n")
	fmt.Fprintf(&b, "Ask the domain's authoritative nameservers directly; other resolvers may keep old answers for a while. Find them with `dig +short NS %s`, then for each record (replace NAMESERVER with one of them):\n", domain)
	var here, elsewhere []string
	seen := map[string]bool{}
	for _, r := range records {
		if actionOf(r) == actionPerson {
			continue
		}
		cmd := fmt.Sprintf("dig +short %s %s @NAMESERVER", r.Type, fqdnDot(r.FQDN))
		if seen[cmd] {
			continue
		}
		seen[cmd] = true
		if _, inZone := zoneName(r.FQDN, domain); inZone {
			here = append(here, cmd)
		} else {
			elsewhere = append(elsewhere, cmd)
		}
	}
	for _, c := range here {
		fmt.Fprintf(&b, "  %s\n", c)
	}
	if len(elsewhere) > 0 {
		host := strings.TrimSuffix(rs.MailHost, ".")
		fmt.Fprintf(&b, "The mail server's name %s belongs to another zone: ask the nameservers of that zone instead (find them with `dig +short NS` and the zone's name, the part of %s that is registered):\n", host, host)
		for _, c := range elsewhere {
			fmt.Fprintf(&b, "  %s\n", c)
		}
	}
	b.WriteString("A long TXT value comes back as several quoted strings; joined without spaces, they must equal the value given. ")
	b.WriteString("The domain's DNS records page in the mail server's administration checks every record again each time it is opened.\n")
	return b.String()
}

func fqdnDot(name string) string {
	return strings.TrimSuffix(name, ".") + "."
}

func writeAgentStep(b *strings.Builder, n int, r MailRecord, domain string) {
	verb := "Add"
	switch actionOf(r) {
	case actionReplace:
		verb = "Replace"
	case actionRemove:
		verb = "Remove"
	}
	fmt.Fprintf(b, "%d. %s %s record %s (%s)\n", n, verb, r.Type, fqdnDot(r.FQDN), recordPurposeText(r.Kind))
	if len(r.Found) > 0 && verb != "Add" {
		fmt.Fprintf(b, "   There now: %s\n", strings.Join(r.Found, " | "))
	}
	if verb != "Remove" {
		values := wantValues(r)
		label := "Value"
		if verb == "Replace" {
			label = "New value"
		}
		if len(values) > 1 {
			label += "s"
		}
		fmt.Fprintf(b, "   %s: %s\n", label, strings.Join(values, " | "))
		if r.Type == "TXT" && len(r.Want) > maxTXTString {
			fmt.Fprintf(b, "   Split as: %s\n", txtStrings(r.Want))
		}
		fmt.Fprintf(b, "   TTL: %d\n", r.TTL)
	}
	if r.Note != "" {
		fmt.Fprintf(b, "   Why: %s\n", r.Note)
	}
	if _, inZone := zoneName(r.FQDN, domain); !inZone {
		fmt.Fprintf(b, "   This name is not part of %s: enter it in the zone it belongs to.\n", domain)
	}
}
