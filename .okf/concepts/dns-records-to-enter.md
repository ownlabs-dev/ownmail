---
type: Core Concept
title: DNS records to enter
description: OwnMail lists every record a domain needs, checks it at the authoritative nameservers and shows its state, but never writes DNS.
tags: [dns, mail, records]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T16:30:00Z }
sources:
  - id: mailrecords
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/mailrecords.go
    title: internal/control/mailrecords.go
  - id: records-section
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/web/src/modules/mail/RecordsSection.tsx
    title: web/src/modules/mail/RecordsSection.tsx
  - id: mailrecords-copy
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/mailrecords_copy.go
    title: internal/control/mailrecords_copy.go
  - id: issue-12
    resource: https://github.com/ownlabs-dev/ownmail/issues/12
    title: "Issue #12: copy instructions for an AI agent and a zone file"
  - id: usage
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/Usage.md
    title: docs/Usage.md (which providers import zone files)
  - id: cloudflare
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/dns/cloudflare.go
    title: internal/dns/cloudflare.go
  - id: dns-pkg
    resource: https://github.com/ownlabs-dev/ownmail/tree/main/internal/dns
    title: internal/dns (lookups only)
  - id: issue-1
    resource: https://github.com/ownlabs-dev/ownmail/issues/1
    title: "Issue #1: Run on its own"
  - id: pr-2
    resource: https://github.com/ownlabs-dev/ownmail/pull/2
    title: "PR #2: run on its own with sign-in, administration and DNS records"
---

# Rule

OwnMail knows which records a mail domain needs, lists them for the person
to enter at their DNS provider and checks them. It **never writes DNS**:
there is no DNS provider connection, and `internal/dns` is only the lookup
part of the package it came from.[^mailrecords] [^issue-1] [^pr-2]

# The records

`GET /api/mail/domains/{domain}/records` lists, per domain: MX, SPF (`mx`
inserted into an existing SPF record), DKIM, DMARC (an existing policy is
fine), and optionally SRV for submissions and IMAPS, autoconfig and
autodiscover CNAMEs and CalDAV/CardDAV SRV with TXT `path=/dav/`. With every
domain it also lists the mail host's own A/AAAA and SPF records, plus a hint
for the reverse name (PTR) of the server's addresses, which only the
hoster can set.[^mailrecords] With incoming relays (#180) the MX row wants
their MX hosts (or the mail host at 10 and backups at 20) and SPF names the
mail host as `a:<mail host>` when it is no MX; see
[Receiving through a relay](/concepts/incoming-relays.md).

**MTA-STS** (#17, `internal/control/mtasts.go`): for an active domain the
list has two recommended records, `mta-sts` (CNAME to the mail host) and
`_mta-sts` TXT `v=STSv1; id=<id>`, the id a hash of the policy, so it
changes with the mode. The policy (`mode: testing` or `enforce`, `mx:` the
mail host, `max_age: 604800`) is served at
`https://mta-sts.<domain>/.well-known/mta-sts.txt` through the proxy, which
gets the name's certificate after `ProxyCertificateAllowed` confirms it,
like `autoconfig.`. `enforce` is refused with `-tls internal`.[^mailrecords]
A **DKIM key change** (#18, `internal/control/dkim.go`): an admin starts it
(`StartDKIMKeyChange`, `POST …/dkim-change`); a new key is stored as
`pending` (pushed, never signing; selector `op` + date, a letter added
when taken; one at a time) and listed as `dkim-next`, needed. Once its TXT
is visible at the authoritative nameservers (the background loop every 5
minutes, or at once when an admin who may change things opens the list),
`ActivateDKIMKey` makes it active and retires the old one with
`RetiredAt`. The old record is listed as `dkim-old`, optional, "keep until"
for 7 days, then "can be removed" only while it is still found.
`CancelDKIMKeyChange` drops a waiting key.[^mailrecords]

**TLS reports** (#17, `internal/control/tlsreports.go`): a third
recommended record, `_smtp._tls` TXT `v=TLSRPTv1; rua=mailto:tls-reports@<mail host>`,
counts as right when the only TLS-RPT record there contains our address
(other addresses beside it are fine). The mail service accepts that
address itself (`config.TLSReportLocal`, only at the host name and only
when no mailbox or alias has it), reads the report (`internal/mail/tlsrpt`:
`application/tlsrpt+gzip`/`+json`, 8 MiB message, 4 MiB once unpacked) and
keeps the parts about its own domains in `mail.db` (`tls_reports`,
`config.TLSReportKeep` 100 days, one row per organisation, report and
policy). The control plane reads them over `GET /tls-reports` and sums up 30
days per domain (`MailTLSReports`, API `…/tls-reports`, tool
`get_tls_reports`); failures also become a [notice](/concepts/notifications.md).[^mailrecords]

# Needed or optional

A record is needed when mail is not delivered, accepted or trusted without
it. The names programs look up to set themselves up (the SRV records of
RFC 6186 and RFC 6764, autoconfig, autodiscover) are `optional`: they do
not count as work left, and the web interface groups them, closed, under
"For setting up mail programs" with how many are set up; their rows say
"Recommended" until they are.[^mailrecords] [^records-section] This is why
hosted mail such as Google's asks for only MX, SPF, DKIM and DMARC: the
records of its servers live in its own DNS, and its programs know the
servers, so nothing has to be looked up at the person's domain.

The `autoconfig` and `autodiscover` CNAMEs only help when the reverse proxy
has a certificate for those names; see [Packaging](/subsystems/packaging.md).

A domain with an [own name for mail programs](/concepts/own-name-for-mail-programs.md)
gets its record too (CNAME to the mail host, or A/AAAA with the server's
addresses), optional like the others; the SRV records for submissions and
IMAPS name it once it is in use (one to the mail host still counts as ok).

Each record has name, type, value, a TTL suggestion (3600) and a live state
`ok`, `missing`, `different` (with what was found) or `unknown` when a
lookup failed. `can_apply` stays in the JSON, always false, with an
`apply_note`, so the web module shows "enter these at
your DNS provider".[^pr-2]

# Cloudflare's proxy

A record set to "Proxied" at Cloudflare answers with Cloudflare's addresses,
and the proxy passes only web traffic, so a proxied mail server name means
no mail and no mail programs. OwnMail keeps Cloudflare's published address
ranges in code and, when the mail server name, `autoconfig` or
`autodiscover` answer with them, tells the person to set the record to
"DNS only" (grey cloud); it can tell even before the server's addresses are
known. The health check of the mail server name carries
`cause: "cloudflare_proxy"` for the web interface's sentence. Detection by
addresses needs no lookup of the nameservers. The ranges change rarely;
update them from cloudflare.com/ips when they do.[^cloudflare] [^mailrecords]

An A or AAAA record of the mail server name of a kind the server has no
address of is not optional: it leads elsewhere and has to be removed.[^mailrecords]

# All records at once

The answer also carries `zone_file` and `agent_instructions`: the records
that are missing or different (never those in place) as an RFC 1035 zone
file and as instructions for an AI agent. They are built in Go from the
answer itself (`mailrecords_copy.go`), so the web interface's two copy
buttons and the MCP tool `get_mail_records` hand out the same text; both are
empty when nothing is to be done.[^mailrecords-copy] [^issue-12]

- missing, or different with a value: an entry (agent: add or replace,
  with what is there now). TXT values are written as quoted strings of at
  most 255 bytes, `"` and `\` escaped, other non-printable bytes as `\DDD`.
- different with nothing OwnMail can write (several SPF/DMARC records, an
  SPF record it refuses to change, so `want` equals what is found): only a
  comment; the agent is told to leave it to a person. A stray A/AAAA of
  the mail server name: a comment in the zone file, "remove" for the agent.
- unknown: left out of the zone file; the agent is told to check it first.
- optional records are included after the needed ones, marked as such.
- names outside the domain (a mail server name under another domain) are
  commented out in the zone file, since an import into the domain's zone
  would refuse them.
- names behind Cloudflare's proxy get a line to set them to "DNS only".

Providers differ in what an import does to existing records (Hetzner's API
and `pdnsutil zone load` replace, Route 53 fails on existing records,
Cloudflare appears to add); the web interface warns, and docs/Usage.md has
the table with what could be checked.[^usage]

# Lookups

Lookups ask the domain's authoritative nameservers directly, so a record
just entered is seen at once, and fall back to the system resolver.[^dns-pkg]

# Not listed

DANE (TLSA) records are not listed: they need DNSSEC, which OwnMail cannot
check or set up.

[^mailrecords]: internal/control/mailrecords.go
[^issue-1]: "Issue #1: Run on its own"
[^pr-2]: "PR #2: run on its own with sign-in, administration and DNS records"
[^dns-pkg]: internal/dns (lookups only)
[^records-section]: web/src/modules/mail/RecordsSection.tsx
[^cloudflare]: internal/dns/cloudflare.go
[^mailrecords-copy]: internal/control/mailrecords_copy.go
[^issue-12]: "Issue #12: copy instructions for an AI agent and a zone file"
[^usage]: docs/Usage.md (which providers import zone files)
