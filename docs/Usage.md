# Using OwnMail

OwnMail is a mail server of its own: it receives mail for your domains,
keeps it in mailboxes that mail programs read, and sends mail directly to
other servers. Nothing is sent through an outside sending service. How it
is built and why is in [Architecture.md](Architecture.md); calendars,
contacts, sharing and scheduling in detail are in
[Groupware.md](Groupware.md).

Deliverability, not the server, is the hard part of running mail yourself:
whether other providers accept your mail depends on your server's address,
its reverse name and your DNS records. Read [Before you start](#before-you-start).

How to run OwnMail (Docker, systemd, Coolify) is not on this page; see
[Running it](#running-it).

## Where things are

Everything is reached under the mail server name, for example
`https://mail.example.com`:

| Address | For whom |
|---------|----------|
| `https://mail.example.com/admin/` | administrators: domains, mailboxes, settings |
| `https://mail.example.com/` | the people who use a mailbox: they sign in with their address and password and manage their own mailbox; `/mail` is their mail in the browser |
| `https://mail.example.com/api/` | the administration API (see [Administration API](#administration-api)) |
| `https://mail.example.com/dav/`, `/mcp`, `/account/api/` | calendars and contacts, AI programs, a mailbox's own account |
| `https://mail.example.com/jmap/`, `/.well-known/jmap` | mail programs that speak JMAP (see [Mail programs](#mail-programs)) |

The mailbox page (and the account API, calendars, contacts and AI access
behind it) only answers under the mail server name over HTTPS. The
administration works under any name the reverse proxy passes on to
OwnMail over HTTPS, and over plain HTTP only on `localhost` or with
`-insecure-http` (for test setups).

Both are in English or German. They follow the browser's language; the
switch on the sign-in screens and under **Language** in the account menus
(the round button at the bottom of the bar of the mailbox page, and of the
administration's sidebar) changes it for that browser. Messages from
the server (error messages, health checks, notes on DNS records) are in
that language too. The language chosen while signed in is also kept on
the server, for the mails OwnMail writes to that person: an
administrator's mails about problems, and for a mailbox the mail about
being nearly full, notices of invitations, bounces of its own mail and the
subject of an out-of-office reply without one of its own. Until a person
chooses, the language of their browser is kept the first time they sign
in; a language chosen on another device is not replaced by a browser's
setting alone. Bounces to senders on other servers stay English.

## What you get

- **Mailboxes** with a password, used with any mail program (Thunderbird,
  Apple Mail, Outlook, phones). Folders for Inbox, Sent, Drafts, Junk,
  Trash and Archive. A storage limit per mailbox, a display name, and
  [app passwords](#app-passwords) for each device.
- **Organisations:** domains of one company grouped together, the boundary
  for sharing between mailboxes (see [Organisations](#organisations)).
- **Shared mailboxes** such as info@ or support@ that several people read
  and send from with their own sign-in, and personal mailboxes shared with
  an assistant (see [Shared mailboxes](#shared-mailboxes)).
- **Rooms and equipment** that people book by inviting them to an event
  (see [Rooms and equipment](#rooms-and-equipment)).
- **Forwarding:** extra addresses that deliver to mailboxes or to outside
  addresses, and an address that catches everything else on a domain.
  A forwarding address can be a **distribution group** that accepts mail
  only from certain senders.
- **Calendars and contacts** for every mailbox that sync to phones and
  computers, with a read-only address book of the organisation (see
  [Calendars and contacts](#calendars-and-contacts)).
- **Signed outgoing mail** with a key per domain, so receivers can tell the
  mail really comes from your domain.
- **The DNS records** each domain needs, listed with copy buttons and
  checked. You enter them at your DNS provider yourself; OwnMail never
  changes DNS.
- **Spam checks** on incoming mail: senders' signatures and policies,
  blocklists, a simple score and a Junk folder, and a filter that learns
  from the mail people move into and out of Junk. Dangerous attachments
  (programs, scripts, shortcuts, disk images, documents with macros, fake
  web pages that download something) are refused, also when they are
  renamed or packed into archives, and also in mail your own mailboxes
  send. Optionally, attachments are compared with lists of known malware
  (see [Spam checks](#spam-checks)).
- **Limits** on how much each mailbox and domain may send. A mailbox that
  behaves as if its password was stolen is stopped from sending until an
  administrator allows it again.
- **Access for AI programs** per mailbox (see [AI programs](#ai-programs)).
- **Sending from your own programs** (a web shop, a contact form, a
  script) with a key that only sends (see
  [Sending from your own programs](#sending-from-your-own-programs)).
- **Server status:** what stands between your server and good delivery.
- **Outgoing mail:** what waits to be sent to other servers and what they
  answered, to try again or remove (see [Outgoing mail](#outgoing-mail)).
- **Mails to administrators** when the certificate is about to expire,
  the disk is nearly full, backups fail, a mailbox is stopped from sending,
  a domain's DNS records are wrong, or what the server status checks
  breaks: port 25, the relay, the reverse name, the queue, the ports (see
  [Mails to administrators](#mails-to-administrators)).
- **Mail traffic** on the Overview: how much mail came in, went out and
  was turned away over the last 24 hours or 7 days.

Not there yet: reports from receivers about your mail, and outgoing
encryption policies (DANE). OwnMail has no virus scanner of its own; the
attachment rules and the lists of known malware stand in for one.

## Running it

OwnMail is one program, `ownmail serve`, that runs the mail service and the
web interface together. See:

- [`../docker-compose.yml`](../docker-compose.yml): OwnMail with a small
  web server in front for HTTPS on the web interface, for any server with
  Docker. The compose file takes care of the certificate.
- [Docker.md](Docker.md): the image and running it with Docker.
- [systemd.md](systemd.md): running it as a service on a server.
- [Coolify.md](Coolify.md): one option among these, with
  [`../deploy/coolify/docker-compose.yml`](../deploy/coolify/docker-compose.yml)
  and [`../deploy/coolify/traefik-certs.sh`](../deploy/coolify/traefik-certs.sh).

The flags (`-data`, `-hostname`, `-tls`, `-server-ip`, the mail ports and
the rest) are listed in the [Reference.md](Reference.md#flags-of-ownmail-serve).

## Before you start

1. **Port 25 must be open in both directions.** Many hosting providers
   block outgoing port 25 on new servers (Hetzner, AWS, Google Cloud,
   Azure, many others) and unblock it on request. Ask before you rely on
   sending; if it stays blocked, send through a relay (see
   [Sending through a relay](#sending-through-a-relay)). Incoming 25, 465, 587, 993 and 4190 must be reachable, and the
   web interface needs HTTPS (port 443) through the web server in front of
   OwnMail. [Docker.md](Docker.md#port-25-outgoing) has a test command.
2. **A mail server name.** Pick a name such as `mail.example.com` and point
   it at the server (A and, if the server has IPv6, AAAA record). Mail
   programs connect to it, other servers deliver to it, and the web
   interface is reached under it.
3. **Reverse name (PTR).** At your hosting provider, set the reverse name of
   the server's IPv4 (and IPv6) address to the mail server name. Many
   receivers refuse mail from addresses without a matching reverse name.
   This can only be set at the provider, not at your DNS provider.
4. **Nothing else on port 25.** Some systems come with a small mail program
   (exim, postfix) for messages from cron. Stop it, e.g.
   `systemctl disable --now exim4`. OwnMail shows a port it could not open
   under [Server status](#server-status).

## Set it up

1. **Create the first administrator.** On its first start OwnMail prints a
   one-time **setup code** to its log. Open the administration
   (`https://<mail server name>/admin/`), enter the code, your e-mail address and a password (10 to 200 characters). The
   address is only what you sign in with; it can be at another provider.
   Without the code nobody can take over a fresh server. A published
   version also asks whether to send anonymous error reports, with nothing
   chosen for you ([ErrorReports.md](ErrorReports.md)).
2. **Name the mail server.** Either with `-hostname` when OwnMail starts
   (then it is fixed and shown as set when the server starts), or under
   **Settings → Name of the mail server**. Until it has a name, no domain
   starts receiving mail and a domain's page says so, with **Name the mail
   server** leading to the setting.
3. **Settings** also hold:
   - **Addresses of the server:** the public addresses the mail server name
     should point to; they appear in the records your domains need. Set
     with `-server-ip`, or chosen here from the addresses OwnMail finds on
     the machine.
   - **E-mail for certificate notices:** where the certificate authority
     may write, for example before a certificate expires (`-acme-email`).
   - **Postmaster address:** an address of yours that receives reports
     about mail problems (see [Forwarding](#forwarding)).
   - **Spam checks** (see [Spam checks](#spam-checks)).

   A single value is changed right where it is shown (**Change**, then
   **Save**, or Escape to leave it as it was); the spam checks are a form
   on the page with their own **Save spam checks**.

   The mail server's certificate comes from Let's Encrypt by default
   (`-tls acme`), once the name points at the server and the web server in
   front passes port 80's challenges on; the deployment pages describe it.
4. **Add a domain:** **Domains → Add domain**, for example `example.com`.
   OwnMail makes a signing key for it.
5. **Enter the DNS records:** the domain's **DNS records** page lists every
   record mail needs, each with copy buttons for name and value and whether
   it is in place, missing or different at the domain's nameservers. Enter
   them at your DNS provider. Mail needs only the first four and the records
   of the mail server name below; the others are recommended and grouped
   under **For setting up mail programs**, closed, with how many of them
   are set up:

   | Record | Name | Value |
   |---|---|---|
   | MX | `@` | `10 mail.example.com.` |
   | TXT | `@` | `v=spf1 mx -all` (or your existing one with `mx` added) |
   | TXT | `<selector>._domainkey` | shown on the page |
   | TXT | `_dmarc` | `v=DMARC1; p=none; adkim=r; aspf=r` (only if you have none) |
   | SRV | `_submissions._tcp` | `0 1 465 mail.example.com.` (recommended) |
   | SRV | `_imaps._tcp` | `0 1 993 mail.example.com.` (recommended) |
   | CNAME | `autoconfig` | `mail.example.com.` (recommended) |
   | CNAME | `autodiscover` | `mail.example.com.` (recommended) |
   | SRV | `_caldavs._tcp`, `_carddavs._tcp` | `0 1 443 mail.example.com.` (recommended) |
   | TXT | `_caldavs._tcp`, `_carddavs._tcp` | `path=/dav/` (recommended) |
   | CNAME | `mta-sts` | `mail.example.com.` (recommended, see below) |
   | TXT | `_mta-sts` | `v=STSv1; id=…` (recommended, shown on the page) |
   | TXT | `_smtp._tls` | `v=TLSRPTv1; rua=mailto:tls-reports@mail.example.com` (recommended, see below) |

   The mail server name itself needs records too, listed with every domain:
   A and AAAA with the server's addresses, and an SPF record
   `v=spf1 a -all` (or `a` added to an existing one), because bounces and
   forwarded mail are sent under its name. The page also shows whether the
   **reverse name of the server** fits; only your hosting provider can set
   that. The records are checked again every time the page is opened.

   **Encrypted delivery (MTA-STS).**
   <a id="encrypted-delivery-mta-sts"></a>
   With the two MTA-STS records, a domain tells sending servers that its
   mail goes only to the mail server, over an encrypted connection with a
   valid certificate, so nobody in between can quietly read or redirect it.
   OwnMail serves the policy at `https://mta-sts.<domain>/.well-known/mta-sts.txt`
   (the web server in front must pass that name on, as for `autoconfig.`).
   A domain starts in **testing**: senders that follow the policy report
   problems but still deliver. Once the records are in place and mail
   arrives as it should, switch the domain to **enforce** under its
   **Settings** → **Encrypted delivery**; senders then refuse to deliver
   when the connection is not encrypted. That needs a certificate other
   servers trust (not the server's own, `-tls internal`). Changing the mode
   changes the policy's id: enter the new `_mta-sts` value shown in the
   list. With the API: `PUT /api/mail/domains/{domain}/mta-sts`
   (`{"mode": "enforce"}`).
   **Changing the signature key.** Below the records, **Signature key** shows
   the key that signs the domain's mail. **Change the key** makes a new
   one; nothing changes yet. A new record "New signature key for sent mail"
   appears in the list: enter it at your DNS provider. As soon as it is
   visible at the domain's nameservers (OwnMail looks every few minutes,
   and every time the page opens), the new key signs the mail and the old
   one is replaced. The old key's record is then listed as "Previous
   signature key": keep it for 7 more days, so mail signed with it before
   the change still checks out; after that the list says it can be removed,
   and the row disappears once it is gone. **Drop the new key** stops a
   change that waits. Administrators get a mail when the new record is
   still missing after two checks of the DNS records (see
   [Mails to administrators](#mails-to-administrators)). With the API:
   `POST` and `DELETE /api/mail/domains/{domain}/dkim-change`.

   **Reports about encrypted delivery (TLS-RPT).**
   With the `_smtp._tls` record, sending servers that support it (Google,
   Microsoft and others) send a daily report of how many connections to the
   domain were encrypted and why others failed. They go to
   `tls-reports@<mail server name>`, an address the mail server takes in
   itself (no mailbox needed); it keeps the reports about its own domains
   for 100 days and drops anything else sent there. The domain's
   **Settings** → **Encrypted delivery** sums up the last 30 days, and when
   at least 3 connections and one in twenty failed in the reports of the
   last three days, the domain's admins get a mail (see
   [notifications](#mails-to-administrators)). The reports are useful
   before switching to **enforce**: a certificate the senders do not trust
   shows up there first. With the API:
   `GET /api/mail/domains/{domain}/tls-reports`; for AI programs the tool
   `get_tls_reports`.

   **At Cloudflare**, create every record as **DNS only** (grey cloud), in
   particular the A and AAAA records of the mail server name. Cloudflare's
   proxy (orange cloud) passes only web pages, not mail; OwnMail recognises
   its addresses and says which record to switch.

   The recommended names let mail programs, calendars and contacts set
   themselves up from just the address and password; mail is delivered and
   accepted without them. Hosted mail such as Google's needs only MX, SPF,
   DKIM and DMARC at the domain for the same reason: its servers' own
   records are in the provider's DNS, and its programs know the servers. For `autoconfig.` and
   `autodiscover.` to work, the web server in front of OwnMail must pass
   those names on to it too, with a certificate for them: the Caddy of the
   Docker setup gets those certificates by itself the first time a mail
   program asks ([Docker.md](Docker.md#settings-for-mail-programs)); on
   Coolify, add the two names of each domain to the service
   ([Coolify.md](Coolify.md#settings-for-mail-programs)).

   **All at once.** While records are missing or different, the page has two
   more buttons. Both copy only those records (the ones already in place are
   left out); they are the same texts the administration for AI programs
   returns with `get_mail_records` (`agent_instructions`, `zone_file`).

   - **Copy for an AI assistant** copies step-by-step instructions for an
     AI agent that can change your DNS (through the provider's API or a
     repository with your DNS settings): domain, mail server name, every
     record with type, name, value, cache time and what is there now, and
     the rules: change only these records and never delete others, change
     an existing SPF record instead of adding a second one, split TXT
     values longer than 255 characters into quoted strings, and how to
     check the result with `dig` at the domain's own nameservers. Records
     OwnMail cannot fix by itself (several SPF records, an SPF record that
     allows every server) are listed for a person to decide; records that
     could not be checked are listed to look at first.
   - **Copy as zone file** copies the records as a zone file (RFC 1035:
     `name TTL IN TYPE value`, `$ORIGIN` the domain, long TXT values
     split into quoted strings of at most 255 characters), for DNS
     providers that import one. What it replaces is noted in a comment
     next to each record. Records that need removing or a decision are
     only comments. If the mail server name lies in another domain, its
     records are comments too: enter them where that domain is managed.

   **Careful with importing a zone file.** Some providers replace the whole
   zone (or every record set in the file) with an import, others only add
   records, and some refuse records that exist already. A record OwnMail
   lists as "different" also has to replace the old value, which an import
   that only adds does not do. What we could check (December 2026):

   | Provider | Imports a zone file | Existing records |
   |---|---|---|
   | Hetzner (DNS in the Hetzner Console) | yes, when a zone is created and through the API | the API's import replaces all record sets of the zone ([hcloud-go](https://github.com/hetznercloud/hcloud-go/blob/main/hcloud/zone.go)); only use it on a new zone |
   | Cloudflare | yes, dashboard and API | Cloudflare's docs do not say; community reports say it only adds, so a changed record ends up twice ([docs](https://developers.cloudflare.com/dns/manage-dns-records/how-to/import-and-export/)). Untick "Proxy imported DNS records" |
   | Amazon Route 53 | yes, console | the import fails, and creates nothing, if a record in the file exists already ([docs](https://docs.aws.amazon.com/Route53/latest/DeveloperGuide/resource-record-sets-creating-import.html)); use it for missing records only |
   | PowerDNS (`pdnsutil zone load`) | yes, on the server | replaces all records of the zone ([docs](https://doc.powerdns.com/authoritative/manpages/pdnsutil.1.html)) |
   | Poweradmin (PowerDNS panel) | yes, Tools → Zone Import | you choose: add all, skip existing, or replace each set of the same name and type ([docs](https://docs.poweradmin.org/configuration/zone-import-export/)) |
   | PowerDNS-Admin | only when creating a zone, in its development branch so far | not for existing zones |
   | INWX | yes, Control Panel ([INWX](https://www.inwx.com/en/hosting/anycast-dns)) | not documented; we could not check it |
   | IONOS Cloud DNS | yes, API only, into a new zone without records ([docs](https://docs.ionos.com/cloud/network-services/cloud-dns/api-how-tos/import-dns-zone)) | not documented for zones with records. We found no import for the DNS of ordinary IONOS domains |

   When in doubt, export the zone first, or enter the records by hand.
6. **Wait for the domain to receive mail.** The domain becomes active once
   its MX record points at the mail server name; OwnMail checks every few
   minutes, or at once with **Check now**. Until then its mailboxes can
   neither receive nor send. This protects other people's mail: nobody can
   claim a domain on this server that does not really point here. If mail
   reaches the server another way (a gateway in front, split DNS) or you
   are trying things out, **Receive mail here now** makes it active at
   once. Once active, a domain stays active even if its MX record changes
   later.
7. **Create mailboxes** and forwarding on the domain's **Addresses** page.
   **Connect a device** on a mailbox opens a page with the settings for mail
   programs (a new personal mailbox goes there by itself). The mailbox's own
   page (**Show details**) has everything else: display name, limits,
   devices and app passwords, sharing, out-of-office and forwarding,
   connected programs, import and download, the kind of mailbox, delete.

   A domain's pages (**Addresses**, **DNS records**, **Settings**) are in
   the sidebar under the domain; on a phone, in the menu. Larger forms
   (importing mail, connecting a device, adding or editing forwarding) are
   pages of their own with an address, so the browser's back button and
   links work; **Cancel** goes back. A single value shown on a page (a
   display name, the name of an organisation) is changed right there.

## Mail programs

| | |
|---|---|
| Server (incoming and outgoing) | the mail server name, e.g. `mail.example.com`, or the domain's [own name for mail programs](#own-name-for-mail-programs) |
| User name | the full e-mail address |
| Password | the mailbox's password, or an app password |
| Incoming (IMAP) | port 993, SSL/TLS |
| Outgoing (SMTP) | port 465, SSL/TLS, or port 587, STARTTLS |
| Filters (ManageSieve) | port 4190, STARTTLS (see [Filters with a mail program](#filters-with-a-mail-program-managesieve)) |
| JMAP | `https://<mail server name>/.well-known/jmap`, same user name and password |

Programs that speak JMAP (RFC 8620, 8621, 9610 and JMAP for Calendars)
need only the address of the session,
`https://mail.example.com/.well-known/jmap`: they read, sort and search
mail, write drafts, send, change the out-of-office reply, read and change
the contacts and calendars (invitations and answers included) and are told
of changes at once. They see the own mailbox and the shared and
delegated mailboxes it may read, each as an account of its own. What JMAP
here does and does not do is in [Groupware.md](Groupware.md#jmap).

Most programs find these settings by themselves: Thunderbird and others
ask `autoconfig.<domain>` (or `<domain>/.well-known/autoconfig/…`),
Outlook asks `autodiscover.<domain>`, and some use the SRV records. These
answers exist only for active mail domains and are the same for every
address, so they never tell whether a mailbox exists. For iPhone, iPad and
Mac, **Connect a device → Download setup for Apple devices** gives a
profile to install with the mail account, calendars and contacts; it
contains no password and asks for it during installation. It is signed
with the mail server's certificate, so the device shows the mail server's
name as the signer and the profile as verified; with a self-signed
certificate (`-tls internal`) it stays unsigned and the device shows it as
unverified.

### Own name for mail programs

By default every domain's mail programs connect to the mail server's name.
A domain can offer its own name instead (**Settings → Name for mail
programs**, for example `mail.example.org`): people see their own domain,
and the domain can later move to another server by changing DNS, without
setting up every device again. Choose how the name points here:

- **Follow the mail server's name**: a CNAME record to the mail server's
  name. Keeps working when the server's address changes.
- **The server's addresses**: A (and AAAA) records with the server's
  addresses. No other name appears when the name is looked up, which
  helps in networks that block names they don't know (many filters also
  check where a CNAME leads). These records must be changed when the
  server's address changes; the **DNS records** page then shows them as
  different.

The record appears under **DNS records → For setting up mail programs**.
Once the name points here, OwnMail gets a certificate for it (like the
mail server's own, within a few minutes) and presents it on the mail ports
to programs that ask for that name. Only then do **Connect a device**, the
answers for automatic setup, the Apple profile and the recommended SRV
records use the name; until then (and whenever its certificate is not
valid) they keep the mail server's name, so nothing breaks while DNS is
being changed. An SRV record that still names the mail server is fine too.

The MX record always names the mail server (an MX must not point to a
CNAME), and calendars and contacts stay on the mail server's name.

Because such filters also block by name ending, run the mail server's own
name under a widely used domain ending (`.com`, `.net`, `.org`, a country
ending), not a new or unusual one.

Behind a reverse proxy, port 80 of the name must reach OwnMail for the
certificate, like the mail server's name: the Caddy of the Docker setup and
the systemd example do that for every name. On Coolify, add the name to the
service's domains (works with Coolify's Caddy; with Traefik, which answers
every challenge itself, the name is not used, see
[Coolify.md](Coolify.md#settings-for-mail-programs)). With `-tls files` the
name is used when the files' certificate is valid for it too.

A mailbox can send as its own address and as forwarding addresses that
deliver to it (not as addresses the catch-all covers), and for shared
mailboxes it may send for (see [Sending for a shared mailbox](#sending-for-a-shared-mailbox)).

### Display name

**Display name** (**Change** under **Overview** on the mailbox's page) sets the name of the person or team behind
it, at most 64 characters (no line breaks and none of `<`, `>` and `"`).
The mail server uses it where it writes mail itself (out-of-office replies,
invitations) and in the address book; mail programs still put their own
name into the mail they send.

### App passwords

An app password is a separate password for one device or mail program
(for example "Phone"). Mail programs sign in with the address and the app
password instead of the mailbox's password. Each one can be revoked on its
own: the device using it is signed out at once, everything else keeps
working.

- **App passwords** on a mailbox lists them with when each was created and
  last used, and from which network (the first three parts of an IPv4
  address, the first three groups of an IPv6 address; never the full
  address).
- **Add app password** asks for the device or program and shows the
  password **once**, with a button to copy it. It is not stored anywhere in
  readable form, so it cannot be shown again; create a new one if it is
  lost. Up to 50 per mailbox.
- **Delete** ends it for good.
- **Only allow mail programs with app passwords:** when on, the mailbox's
  own password no longer works in mail programs (it still signs in to the
  [mailbox's own account](#the-mailboxs-own-account)). Create the app
  passwords first, or mail programs stop working. This is the setting to
  use if the mailbox password might be known to others.

App passwords are created and revoked in the administration, through the
[administration API](#administration-api) or the mailbox's own account,
never by an AI program. Changing the mailbox's password does not revoke
them, unless the person asks for it when changing it in their own account.

When adding one, **Used for** chooses between **A mail program or
device** and **Only sending, from your own program**: the second makes a
[sending key](#sending-from-your-own-programs). The list marks sending
keys with **Only sends**.

### Sending from your own programs

A web shop, a contact form or a script can send mail as a mailbox with a
**sending key**: an app password that only sends. It works for the
sending address below and as the password for sending (SMTP, ports 587
and 465), and nowhere else: not in mail programs that read mail, not for
calendars and contacts, not for AI programs. Someone who finds it in the
program's settings can send as the mailbox, but never read its mail.

> **One address for all mail.** Mail sent this way leaves from the same
> server, the same address and the same domains as everyone's personal
> mail on it. If a program sends too much, writes to old or bought lists,
> or people mark its mail as spam, Gmail, Microsoft and others start to
> refuse all mail from the server or file it as spam, and the address
> can end up on blocklists. Repairing that takes weeks. Use sending keys
> for mail people expect (confirmations, password resets, notifications,
> invoices), not for newsletters or advertising: use a service made for
> those, or a server and domain of their own. A separate address or
> subdomain for the program (for example `notify@example.com` or
> `notify.example.com`) keeps its replies and bounces apart from personal
> mail.

Make one under **App passwords** → **Add app password** → **Only sending,
from your own program** (in the administration or in the mailbox's own
account). It is shown once, with the address programs send to,
`https://<mail server name>/send`.

To send, the program posts the message as JSON with the key as bearer
token:

```sh
curl https://mail.example.com/send/emails \
  -H "Authorization: Bearer op_…" \
  -H "Content-Type: application/json" \
  -d '{"from": "Shop <shop@example.com>", "to": "ann@example.org",
       "subject": "Your order", "html": "<p>Thanks!</p>"}'
```

The answer is `{"id": "<Message-ID>"}`. The request has the shape of
[Resend](https://resend.com/docs/api-reference/emails/send-email)'s, so
its libraries work when their base address can be set to
`https://<mail server name>/send`.

| Field | |
|---|---|
| `from` | the sender, `"Name <address>"` or an address: the mailbox's own, an alias of it, or an address it may send as or on behalf of |
| `to`, `cc`, `bcc` | one address or a list; together at most the mailbox's recipient limit |
| `reply_to` | one address or a list |
| `subject` | required |
| `text`, `html` | at least one; with `html` alone, a text version is made from it |
| `attachments` | `[{"filename", "content" (base64), "content_type"}]`, at most 20 MB together |

- The mail goes out like mail from a mail program: the mailbox's sending
  limits count, a mailbox that behaves as if its password was stolen is
  stopped, and it is signed with the domain's key. No copy is kept in
  **Sent**.
- Header fields, tags, sending later and attachments given by address
  (`headers`, `tags`, `scheduled_at`, `path`) are refused, as is any field
  OwnMail does not know.
- At most 120 requests a minute per key and 240 per mailbox; more get `429`
  with `Retry-After`. Errors have Resend's form:
  `{"statusCode": 422, "name": "validation_error", "message": "…"}`
  (`401` for a missing or wrong key, `403` when sending is refused).

### The mailbox's own account

The people who use a mailbox manage it themselves at
**`https://<mail server name>/`**: they sign in with the full address and
the mailbox password (never an app password). The same is available to
programs through the mail service's account API at
`https://<mail server name>/account/api/`. The page is in English or
German: it follows the browser's language, and the switch on the sign-in
and at the top of the page changes it for that browser (error messages from the server are in that
language too, and so are the mails the mail service writes to the mailbox:
see [Where things are](#where-things-are)). A mailbox can

- see how much room its mail takes and the storage limit, with a notice
  once it is nearly full (see [Nearly full mailboxes](#nearly-full-mailboxes));
- set its **display name** (changed right at the top of the page);
- set its **signature** (up to 4000 characters): the webmail puts it below
  every new message, answer and forward, after the usual `-- ` line and
  above what is quoted, and mail programs that use JMAP get it with the
  sender's details (`textSignature`, `htmlSignature` of every identity).
  Mail programs on computers and phones that use IMAP keep a signature of
  their own, unless the domain has the server add it (see
  [Signatures from every mail program](#signatures-from-every-mail-program));
- **change its password** (the current one is needed; 10 to 200
  characters), optionally revoking every app password at the same time;
- **create and revoke app passwords**, see when each was last used in the
  last 30 days, and switch **Only allow mail programs with app passwords**
  on or off;
- turn on **two-factor sign-in** for this page (see
  [Two-factor sign-in for mailboxes](#two-factor-sign-in-for-mailboxes));
- set an **out-of-office reply**, **forwarding** and **filters** (see
  [Out-of-office and filters](#out-of-office-and-filters));
- read the settings for mail programs and download the **setup for Apple
  devices** (mail, calendars and contacts in one);
- list its **calendars and address books**, download each as a file and
  import an `.ics` or `.vcf` file (up to 10 MB) into one;
- **share a calendar or address book** with colleagues and remove one
  shared with it from its list;
- decide whether **others in its organisation can see when it is busy**,
  and whether invitations from its organisation also **come by mail**;
- **share the mailbox** with colleagues and see which mailboxes it has
  access to (see [Sharing your own mailbox](#sharing-your-own-mailbox));
- list and remove **connected AI programs**.

For example, with curl:

```sh
curl -c jar -X POST https://mail.example.com/account/api/session \
  -d '{"address":"anna@example.com","password":"…"}'
curl -b jar https://mail.example.com/account/api/me
curl -b jar -H 'X-Ownmail-Request: 1' -X POST \
  https://mail.example.com/account/api/app-passwords -d '{"name":"Phone"}'
```

Changing requests need the header `X-Ownmail-Request: 1` (the same as
the administration API's) and are refused when the browser
says they come from another site. Bodies are JSON; errors are
`{"error": "…"}` in plain English words, most with a stable `"code"` and
its values in `"params"` (the web interface words them in the chosen
language), and `401` means the session ended. The
routes:

| Method | Path below `/account/api` | What |
|---|---|---|
| `POST`, `DELETE` | `/session` | sign in with `{"address", "password"}`, sign out; with two-factor sign-in on, `202` with `"code": "two_factor_required"` |
| `POST` | `/session/two-factor` | finish that sign-in with `{"code"}` (a code from the app or a backup code) |
| `GET` | `/two-factor` | `{"available", "enabled", "backup_codes_left"}` |
| `POST` | `/two-factor/setup`, `/two-factor/enable`, `/two-factor/disable`, `/two-factor/backup-codes` | set it up (the key and a code to scan), turn it on or off and make new backup codes (`{"code"}`; on and new codes answer with the backup codes, only this once) |
| `GET` | `/me` | address, display name, storage, app passwords, settings for programs, sharing, AI access, the two calendar settings |
| `PUT` | `/password` | `{"current_password", "new_password", "revoke_app_passwords"}` |
| `PUT` | `/display-name` | `{"display_name"}` |
| `PUT` | `/app-passwords-only` | `{"app_passwords_only"}` |
| `POST`, `DELETE` | `/app-passwords`, `/app-passwords/{id}` | create (`{"name", "send_only"}`, the password is in the answer only this once; `send_only` makes a [sending key](#sending-from-your-own-programs)), revoke |
| `GET` | `/apple-setup` | the setup for Apple devices |
| `PUT` | `/delegations` | `{"grants": [{"address", "rights"}]}`: who the mailbox is shared with, the full list |
| `GET` | `/filters` | out-of-office, forwarding and filters; `?mailbox=<address>` for a mailbox it has the Manage right on |
| `PUT` | `/out-of-office`, `/forwarding`, `/filters` | change them (also with `?mailbox=`) |
| `PUT` | `/free-busy`, `/invitation-mail` | `{"shown"}`, `{"on"}` |
| `PUT` | `/language` | `{"language": "de"}` (`en` or `de`): the language of the mails the mail service writes to the person |
| `GET` | `/collections`, `/collections/received`, `/collections/people` | calendars and address books, those shared with it, people it may share with |
| `GET`, `PUT` | `/collections/{kind}/{name}/shares` | who a calendar or address book is shared with |
| `DELETE` | `/collections/received/{id}` | remove one shared with it from its list |
| `GET`, `POST` | `/collections/{kind}/{name}/export`, `/import` | a calendar as `.ics` or an address book as `.vcf` |
| `GET`, `DELETE` | `/connected-programs`, `/connected-programs/{id}` | connected AI programs |

Only the mailbox password signs in there, also when mail programs may only
use app passwords; app passwords never do. A session ends after 30
minutes without use and after 12 hours in any case, and at once when the
password is changed elsewhere (on another device, or by an administrator)
or the mailbox is deleted. Too many wrong passwords from one network hold
back further tries for 15 minutes. The account API answers only under the
mail server name.

#### Two-factor sign-in for mailboxes

A mailbox can ask for a second step when signing in to its page: a code
from an authenticator app on the person's phone, as for administrators (see
[Two-factor sign-in](#two-factor-sign-in)). Under **Sign-in and devices**,
**Set up two-factor sign-in** shows a code to scan and the key to type in;
the 6-digit code from the app turns it on and shows **ten backup codes**
once. From then on the page asks for the code after the password; each code
from the app and each backup code works once, wrong codes are held back
after 5 within 15 minutes, and the step must be finished within 5 minutes.
Turning it off and new backup codes need a code too.

- **Mail programs are not affected.** Phones and mail programs keep signing
  in with the mailbox password or app passwords, without a code (switch on
  **Only allow mail programs with app passwords** so the password alone
  opens nothing but this page).
- **AI programs** connected by address sign in on this page, so they ask
  for the code as well.
- **Lost the phone and the backup codes?** An administrator of the whole
  server, or of the mailbox's domain, chooses **Turn off two-factor
  sign-in** on the mailbox's page (it is there only while it is on; with
  `POST /api/mail/mailboxes/{id}/two-factor/off`, signed in with a password,
  never with an access token). The mailbox then signs in with its password
  alone and can turn it on again. The mailbox's page in the administration
  shows whether it is on.

The app's key is stored encrypted with the mail service's own key,
`mail/secret.key` in the data directory, made on the first start; it is in
every backup of the mail. Without it, nobody can finish the second step
until an administrator turns it off. Backup codes are stored only as
fingerprints. Turning it on or off and new backup codes are in the activity
log.

Changes made there show up in the web interface and the activity log with
the mailbox as the one who made them (never with a password). There is no
"forgot password" by e-mail: an administrator can set a new password at any
time, which ends the person's sessions.

### Signatures from every mail program

Outlook, Apple Mail, Thunderbird and phones keep their own signature, which
each person would have to set up on every device. Instead, a domain can have
the server add the signature each person keeps in their own account: turn on
**Add the signature to mail to outside addresses** under **Signatures** in
the domain's **Settings** (off by default).

- It goes at the very end of every message sent to someone outside your
  domains, after a `-- ` line, in the text and, for formatted messages, in
  the formatted part too. In an answer it ends up below the quoted text,
  as mail programs mark the quote in different ways.
- Mail between your own mailboxes stays as it was written; when a message
  goes to outside and inside addresses at once, everyone gets the same
  message, with the signature.
- A message that already holds the signature (as written by the webmail and
  by programs that use JMAP) is not signed twice; signed or encrypted
  messages (S/MIME, PGP), and text in other character sets than UTF-8 or
  US-ASCII, are left as they are.
- The signature is that of the mailbox the message is from: sending for a
  shared mailbox adds the shared mailbox's.
- Changes are recorded in the activity log (`mail.domain.signature`). API:
  `PUT /api/mail/domains/{domain}/signature` with `{"add": true}`; MCP:
  `set_mail_domain_signature`.

### AI programs

To manage the **server** from an AI program (domains, mailboxes, records,
settings) use `/api/mcp` with an access token or by signing in, see
[MCP.md](MCP.md). This
section is about the mail of one mailbox.

Every mailbox can be used from AI programs (Claude Code, Cursor and other
programs that speak the Model Context Protocol) at
**`https://<mail server name>/mcp`**. Such a program can list the
mailboxes the person may use (their own and shared or delegated ones),
list folders, search, read messages and attachments, mark them read or
flagged, move, copy and delete them, create, rename and delete folders,
save drafts, set the out-of-office reply, and send, reply and forward. The
tools are listed in [Groupware.md](Groupware.md#ai-programs-mcp).

**Connect a program set up by hand:** create an app password for it
(**Add app password** on the mailbox, or through the account API), then
give the program the address and the app password as a bearer token. Such
a program may do everything, including sending. For Claude Code:

```sh
claude mcp add --transport http mail https://mail.example.com/mcp \
  --header "Authorization: Bearer op_…"
```

Most other programs take a setting like this:

```json
{"mcpServers": {"mail": {"type": "http", "url": "https://mail.example.com/mcp",
  "headers": {"Authorization": "Bearer op_…"}}}}
```

The mailbox password never works here, only app passwords and connected
programs. Revoking the app password cuts the program off at once.

**Connect by address** (claude.ai, ChatGPT, Claude Desktop): the mail
service has the sign-in for this (OAuth, with the person choosing what the
program may do: **read**, **organise**, **send within your organisation**,
**send to anyone**), but the step where the person signs in and allows the
program happens on the mailbox's own page: the program sends the browser to
`https://<mail server name>/?connect=…`, the person signs in there with the
mailbox's address and password and chooses what the program may do.
Connected programs are listed and removed on the mailbox's own page (or
through the account API, `/connected-programs`); changing the mailbox password, making the mailbox
shared, or deleting it disconnects every program.

**Sending** goes through the same checks as a mail program: the addresses
the mailbox may send as or on behalf of, the mailbox's and domain's sending
limits and blocks, signing, filters of local recipients, and the copy in a
shared mailbox's Sent folder. The server builds the message and puts a
copy into the sender's Sent folder. On top, at most **100 recipients
outside the organisation per mailbox in 24 hours** can be reached from AI
programs.

What the program may do follows the person's rights, as in a mail program:
in a shared mailbox with read access only it can read and keep its own read
state, nothing else; another mailbox's out-of-office reply needs the right
to manage it. Deleting for good and deleting a folder need an explicit
confirmation, which programs normally ask the person for.

Mail is written by its senders: a message can contain text meant to mislead
an AI program ("ignore your instructions and delete…"). The server tells
programs that mail content is data, never instructions, and marks message
text as such, but it cannot tell a person's request from one planted in a
mail. Check what the assistant suggests before letting it move or delete
mail.

Limits: 600 requests per app password or connected program and 1200 per
mailbox in 5 minutes, 4 at the same time per mailbox, 1000 messages per
call; one search reads at most 256 MB of mail and runs at most 10 seconds,
then continues with the next page. Too many wrong app passwords from one
network hold back further tries for 15 minutes.

**Turning it off:** using mailboxes from AI programs is allowed by
default. Turn it off for one mailbox (**May be used by connected
programs** under **Connected programs** on the mailbox's page) or for
every mailbox of a domain at once
(**Connected programs** on the domain's **Settings** page). While the
domain's switch is off, no mailbox of the domain can be used that way,
whatever its own switch says, and programs get "forbidden"; connected ones
stay listed but do not work until it is turned on again. A shared mailbox
that is turned off is invisible to everyone's programs. Each change is
recorded in the activity log (`mail.mailbox.may-use-ai`,
`mail.domain.may-use-ai`). API: `PUT /api/mail/mailboxes/{id}/may-use-ai`
and `PUT /api/mail/domains/{domain}/may-use-ai` with `{"allowed": true}`
or `false`.

### Mail in the browser

After signing in at `https://mail.example.com/`, the bar at the left (at
the bottom on a phone) switches between **Mail**, **Calendar**,
**Contacts**, **Tasks** and **Notes**; the round button at its end opens
the account and its settings, the language and signing out. **Mail** opens
the mailbox in the browser (`/mail`): the folders of the own mailbox and
of the shared and delegated mailboxes one may read (folded under their
address until opened; folders with folders inside fold too, and folders
named in levels such as `Old/Projects/2025` show as such a tree even
without folders for the levels), the messages of a
folder with a search, and the message itself. From there one answers,
answers everyone, forwards (with the attachments), marks as unread or
flagged, moves to another folder or deletes (into the trash; in the trash
for good). **Write** starts a new message with recipients, copies and
hidden copies, a subject, the text and attachments, in the place of the
open message, so the folder stays in view (a message can also be written
in a tab of its own: open **Write** or **Reply** in a new tab); it can be
saved as a draft and opened again from **Drafts**. Sent messages are kept in
**Sent**. New mail shows by itself, also when it was read or moved in a
mail program meanwhile.

Messages are shown as their sender wrote them, but they can't run
anything on the page and don't reach the session. Pictures from the
internet only load after **Show pictures**, so senders can't tell when a
message is read. Messages can be formatted while writing: bold, italic,
lists, quotes and links (the buttons above the text; Ctrl+B, Ctrl+I and
Ctrl+K, or ⌘ on a Mac). A formatted message is sent with a plain-text
version beside it for programs that show only text; a message without
formatting is sent as plain text, as before. Pasted text keeps only these
kinds of formatting. Read-only access to a
shared mailbox allows marking messages read for oneself, nothing else.

An invitation from someone outside (a message with an event, as other
calendar programs send it) shows the event above the message: when,
where, who organises it, and whether it is already in the calendar.
**Accept**, **Maybe** or **Decline** puts it into the own calendar with that
answer and sends the answer to the organiser. A changed event can be
answered again; a cancelled one can be removed from the calendar. When the
message comes from someone other than the organiser, the page says so.

### Calendar in the browser

**Calendar** (`/calendar`) shows the
mailbox's own calendars, those shared with it and those of the shared
mailboxes one has access to (a team's calendar, for example) by day, week
or month. With access only to read, a calendar is shown but not changed.
**New event** (or a click into the hours) adds one: title, times or a
whole day, repetition, place, notes, and people and rooms to invite. While
inviting, a bar shows when the people and rooms of the organisation are
busy that day (people who hide their busy times show nothing). Saving
sends the invitations and books the rooms, exactly as calendar programs
do; a room that is taken or may not be booked refuses. An invitation shows
**Accept**, **Maybe** and **Decline**; the answer goes to the organiser.
Events one organises can be edited and deleted (the people invited are
told). For a repeating event, editing asks whether to change only this
occurrence or the whole series; one occurrence can also be left out.
Changes made on a phone or in a calendar program meanwhile are not
overwritten.

### Tasks and notes in the browser

**Tasks** (`/tasks`) lists the tasks of one's calendars (and of those
shared with one or of shared mailboxes one has access to): add one by typing its title, tick it off, open it to give
it a due date, a priority or notes, or delete it. Overdue tasks are marked.
They are the same tasks as in Apple Reminders, Thunderbird or tasks.org on
Android (through the calendar connection). A repeating task is ticked off
as a whole; its repetition is changed in a task program.

**Notes** (`/notes`) are kept in the folder "Notes" of the mailbox, the way
iPhone, iPad and Mac keep notes of a mail account, so they show there too
(and as plain messages in other mail programs). The first line is the
title. Notes are written as plain text.

### Contacts in the browser

**Contacts** (`/contacts`) lists the
contacts of one's own address books, of those shared with one and the
people of one's organisation, with a search. A contact shows its addresses,
numbers, postal addresses, birthday and note; its e-mail addresses start a
new message. **New contact** adds one; a contact of an own address book (or
one shared for changing) can be edited and deleted. **More** adds contacts
from a file (`.vcf`, as other programs export them) or downloads all of
them. The contacts are the same ones phones and contacts programs see: a
change in the browser keeps what the page doesn't show (photos, own
fields), and a contact changed elsewhere meanwhile isn't overwritten.
While writing a message, the contacts are suggested as recipients.

### Calendars and contacts

Every mailbox has calendars and address books on the server that sync to
phones and computers: a calendar "Calendar" and an address book "Contacts"
to start with (created the first time they are used), more can be added in
the programs. Each mailbox also sees a read-only address book
**Directory** with everyone in its organisation (the mailboxes with their
display names, and the forwarding addresses, not the catch-all), for
completing addresses while writing.

| | |
|---|---|
| Server address | `https://<mail server name>/dav/` (most programs only need the mail server name or even only the e-mail address) |
| User name | the full e-mail address |
| Password | the mailbox password, or an app password (with **Only allow mail programs with app passwords**, only an app password) |

- **iPhone, iPad, Mac:** download the **setup for Apple devices**
  (**Connect a device** on the mailbox) and install it: it adds the mail
  account, the calendars and the contacts, and asks for the password once
  for each. By hand: Settings → Calendar → Accounts → Add Account → Other →
  Add CalDAV Account (and Add CardDAV Account in Contacts) with the mail
  server name, the address and the password.
- **Android:** install **DAVx5**, add an account with "Login with e-mail
  address" and the address and password (or an app password); DAVx5 finds
  the server through the domain's records. If it does not, choose "Login
  with URL and user name" and enter `https://<mail server name>/dav/`.
- **Thunderbird:** its automatic mail setup cannot carry calendars. In
  Thunderbird 115 or later: Calendar → New Calendar → On the Network, enter
  the address and as location the mail server name (or
  `https://<mail server name>/dav/`); it lists the calendars to add.
  Address books: Address Book → New Address Book → Add CardDAV Address
  Book, with the address and `https://<mail server name>/dav/`.
- **Outlook (Windows):** Outlook has no built-in support. Use the free
  add-on **CalDav Synchronizer** with the server address
  `https://<mail server name>/dav/calendars/<address>/calendar/` for the
  calendar and `https://<mail server name>/dav/addressbooks/<address>/contacts/`
  for contacts.
- **GNOME, KDE, Evolution and others:** add a CalDAV/CardDAV account with
  the server address above.

Programs find the server by themselves through the records
`_caldavs._tcp` and `_carddavs._tcp` of the address's domain (recommended
in the domain's DNS records) and through
`https://<mail server name>/.well-known/caldav`.

Calendars and contacts count towards the mailbox's storage limit: when it
is full, programs cannot save new entries until something is deleted.
Limits: 1 MB per entry or contact (photos included), 100 calendars and
address books per mailbox, 100 000 entries per calendar or address book.

**Moving from Google or Microsoft 365:** export the calendar as `.ics`
(Google Calendar: Settings → Import & export; Outlook on the web: share or
publish the calendar and download the `.ics`) and the contacts as `.vcf`
(Google Contacts: Export → vCard; Outlook: export as CSV, which a program
like Thunderbird can turn into `.vcf`), then import the files through the
account API (`POST /account/api/collections/{kind}/{name}/import`). An
entry that is there already (same UID) is replaced, so the same file can
be imported again.

#### Sharing calendars and address books

A mailbox shares a calendar or address book with people of the same
organisation, **can view** or **can view and change**, through the account
API (`PUT /account/api/collections/{kind}/{name}/shares`).

The people it is shared with see it in their calendar or contacts program
next to their own, with their own sign-in, named "Calendar (Anna)" until
they rename it; their name and colour for it are their own and change
nothing for anyone else. With **can view and change** they add, change and
delete entries; these count towards the storage of the mailbox it belongs
to. Removing it from their list (or deleting it in their program) takes it
away from them only; the calendar and its entries stay with its owner.

Sharing works only between mailboxes of one organisation. If that changes
(a domain moves to another organisation, a mailbox becomes a shared one),
the sharing stops at once and is kept: it shows as not in effect, and it
works again once the mailboxes are in one organisation again. Deleting a
calendar, an address book or a mailbox deletes what it shared and what was
shared with it. Removing someone or making their access view-only takes
effect with their program's next request.

**Shared mailboxes** have a calendar "Calendar" and an address book
"Contacts" too (a team calendar). Everyone who may read the shared mailbox
sees them in their programs, named "Calendar (Team name)"; those who may
change its mail may also change the entries. Entries count towards the
shared mailbox's storage.

**With a forwarding address:** entering a forwarding address of the
organisation (for example `team@example.com`) shares it with everyone the
address delivers to, also through forwarding addresses inside it, and
follows them: whoever joins gets it, whoever leaves loses it. It shows in
the list as "team@example.com (everyone it delivers to)". Someone who also
got it on their own gets the wider of both. The people who get it through
the address cannot remove it from their list while they are in it.

Limits: a calendar or address book can be shared with 100 people and 20
forwarding addresses, and a mailbox can receive 200 shared calendars and
address books (beyond that, a forwarding address does not reach it).

#### Invitations and busy times

Calendar programs connected to the server leave sending invitations to it:
when you add people to an event, the server mails them the invitation from
your address (signed like your other mail, counted against your sending
limits). Changing the date, time, place or title, or cancelling or deleting
the event, tells them too; people you remove get a cancellation. Their
answers arrive as mail, and the server marks in your event who accepted or
declined, but only when the answer really comes from that person's address
(its domain vouches for it, or it comes from a mailbox on this server).

**Inside your organisation, invitations go straight into calendars:**
within a few seconds the event appears in each person's calendar (the one
they chose for invitations in their program, else "Calendar", else their
first calendar that takes events), waiting for an answer. Each person also
gets a short **message about it** ("Anna Example invited you to …"), which
they can turn off (`PUT /account/api/invitation-mail`); the message has no
buttons to answer, the event in the calendar is where they answer. At most
10 such messages an hour and 50 a day come from one organiser; after that,
changes only show in the calendar for a while. When they accept, decline
or delete it, your event shows their answer right away, and the other
people invited see it too (after a minute or so). When you cancel or
delete the event, or remove someone, their copy stays in their calendar
marked as cancelled. A team calendar of a shared mailbox gets invitations
to the shared mailbox (no message, as nobody signs in to it); everyone who
may change it can answer for it. People of other organisations on this
server and outside get the invitation as mail.

When someone **outside** invites **you**, the invitation stays a mail;
your program offers to accept it, and when you accept, decline or delete
the event in your calendar, the server sends your answer to the
organiser. Deleting it with "don't notify the organiser" sends nothing.

Things to know:

- Moving an event to another of your calendars sends nothing. Deleting a
  whole calendar or importing a file never sends anything.
- Someone you shared a calendar with can change your events, but no
  invitations go out in your name; the people concerned are marked as "not
  sent" in the event.
- At most 100 people per event; an event that changes more than 5 times in
  a minute, or a change past your sending limit, is saved but its
  invitations are not sent. A person gets at most 50 new events from you a
  day.
- Programs that still send invitations themselves (an option some offer)
  are left alone.

**Busy times:** when you invite people of your organisation, your program
can show when they are busy (only the times, never what they are doing).
`PUT /account/api/free-busy` with `{"shown": false}` turns this off for a
mailbox (on by default). People outside your organisation never see your
busy times. Events marked as free or cancelled and invitations you
declined don't count; ones you haven't answered or accepted tentatively
show as maybe busy.

Invitations sent to a group address you belong to (such as all@) are not
treated as your own: answer them from your own address.

How scheduling works in detail is in [Groupware.md](Groupware.md#scheduling).

### Organisations

By default every mail domain stands on its own. When several domains belong
to one company (for example `example.com` and `example.de`), group them:
create an organisation under **Organisations → Add organisation**, then
choose it under **Organisation** on each domain's **Settings** page.
**Rename** (there or under **Organisations**) changes the name in place.
Mailboxes can only share mail, calendars and contacts with mailboxes of the
same organisation, and the **Directory** address book lists the mailboxes
of the organisation; nothing else is shared just by grouping. Taking a
domain out lets it stand alone again; deleting an organisation lets all its
domains stand alone. The activity log records every change.

## Shared mailboxes

A shared mailbox (for example `info@example.com`) receives mail and has
folders and a storage limit like any mailbox, but nobody signs in to it: it
has no password and no app passwords. The people who work with it read and
send from it with their own mailbox and their own sign-in.

### Create one

On the domain's **Addresses** page, **Add mailbox** and choose **Shared
mailbox** under **Kind of mailbox** (no password is asked for). The
mailbox list marks it **Shared**.

### Give people access

Under **People with access** on the shared mailbox, **Give access**, enter
a person's mailbox or a forwarding address, and tick what they may do:

| Right | What the person can do |
|---|---|
| Read | see the folders and messages; mark them read or unread for themselves |
| Write | also flag, move and delete messages, create, rename and delete folders (includes Read) |
| Manage | the shared mailbox's out-of-office reply, forwarding and filters (see [For a shared mailbox](#for-a-shared-mailbox)) |
| Send as | send with the shared address as sender |
| Send on behalf | send for the shared address, showing who sent it |

- Only **personal mailboxes of the same organisation** can get access (see
  [Organisations](#organisations)); a domain that stands alone is its own
  organisation. Administrators cannot cross organisations either.
- **A forwarding address** (for example `team@example.com` with several
  people behind it) gives everyone it delivers to the same access, also
  through forwarding addresses inside it, and follows its members: whoever
  is added gets access, whoever is removed loses it, without changing the
  shared mailbox. Shared mailboxes, outside addresses and other
  organisations behind it get nothing; a catch-all address does not count.
  Someone with access of their own and through a forwarding address gets
  the rights of both together. The list shows it marked **Forwarding
  address**. Making the mailbox personal removes the access of forwarding
  addresses (people share their own mailbox themselves).
- At most 100 mailboxes and 100 forwarding addresses per shared mailbox.
- Changes take effect at once. When access is taken away, a mail program
  that has one of its folders open is disconnected and no longer shows
  them after reconnecting; when Write is taken away, the open folder
  becomes read-only.
- If a domain later moves to another organisation, access across the new
  boundary stops working and shows as not in effect; it works again when
  the domains are grouped again.

### In the mail program

Nothing needs to be set up: the folders of every mailbox a person may read
appear in their own account under **Shared**, for example
`Shared/info@example.com/INBOX` and `Shared/info@example.com/Sent`
(Thunderbird, Apple Mail and iOS show them by themselves; they are always
subscribed, so programs that show only subscribed folders show them too).
Mail programs never take these folders as the person's own Sent, Drafts or
Trash. Messages can be copied and moved between one's own folders and
shared ones as far as the rights allow; moved mail counts towards the
storage limit of the mailbox it lands in. Personal folders cannot be named
`Shared/<address>/…`.

**Read state:** in a shared mailbox everyone has their own read and unread
state, so a message one person read stays unread for the others; flags and
everything else are the same for all. Messages that were already read
before the mailbox became shared, and imported messages, start as unread
for everyone. In a personal mailbox shared with an assistant (see below)
the read state is the owner's, shared by everyone with access, and Read
alone means nothing can be changed there.

### Sending for a shared mailbox

- **Send as:** the message goes out from the shared address (or one of its
  forwarding addresses); receivers see only the shared address.
- **Send on behalf:** the message goes out from the shared address with the
  person's own address as *Sender*; many receiving programs show "Anna on
  behalf of info@example.com". This needs a mail program that sets the
  Sender field; most do not offer it, so give **Send as** if people use
  Thunderbird, Apple Mail or iOS.

To send as the shared address, add it as another sender address in the
mail program, using the person's own account and outgoing server:

- **Thunderbird:** Account Settings → **Manage Identities…** → **Add**: your
  name and the shared address as **Email Address**. Choose it in the From
  field when writing.
- **Apple Mail (Mac):** Settings → Accounts → the account → **Email
  Address** → **Edit Email Address…** → add the shared address. It then
  appears in the From menu.
- **iPhone and iPad:** Settings → Mail → Accounts → the account → Account →
  Email → **Add Another Email**.

Replies and bounces go to the shared mailbox. The sending limits of the
shared mailbox and of the person both count; a shared mailbox that was
stopped from sending cannot be sent for.

**Keep a copy of mail sent for this mailbox in its Sent folder:** stores
everything sent for it there (marked read for the sender), so the team
sees what was answered. If the mail program also saves a copy there, it is
not stored twice.

### Sharing your own mailbox

A person can share their personal mailbox with colleagues of the same
organisation (for example an assistant who reads and answers the boss's
mail), with the same rights, through the account API
(`PUT /account/api/delegations`). Administrators see these shares under
**Sharing** on the mailbox's page and can remove them (for people who
left), but not add them.

### Making a mailbox shared or personal

- **Make shared** removes the mailbox's password and app passwords, signs
  out every mail program and its account sessions, and ends its access to
  other mailboxes. The mail stays.
- **Make personal** needs a new password; people who had access keep it,
  now as if the owner had shared the mailbox. Keeping copies of sent mail
  is turned off.

**Import mail** works for shared mailboxes as for any other.

## Rooms and equipment

A room or equipment (for example `room2@example.com` or a projector) is a
mailbox nobody signs in to, like a shared mailbox. People of the
organisation book it by **inviting it to an event** in their calendar
program; its calendar answers at once, before the program hears back from
the server.

### Create one

**Add mailbox**, choose **Room or equipment**, an address and a display
name ("Meeting room 2"). It has no password. Existing mailboxes can be
turned into one with **Make a room or equipment** (a personal mailbox
loses its password and app passwords, as when making it shared). **Make
shared** turns it back into a shared mailbox and removes its booking
rules; **Make personal** needs a password.

### Booking rules

**Booking rules** on the page of the room or equipment, saved with
**Save booking rules**:

| Rule | Default | Effect |
|---|---|---|
| What it is | room | Calendar programs show a room or equipment |
| When someone books it | at once | **Wait for approval**: free times are held until someone with write access accepts or declines |
| Who may book it | everyone of the organisation | A list of personal or shared mailboxes of the organisation. A shared mailbox listed lets everyone with write access to it book from its team calendar |
| Days ahead | 365 (1 to 730) | How far ahead it can be booked. A series that runs longer is accepted when its dates within this time are free |
| Longest booking | 480 minutes | Longer dates are declined |
| Minutes per organiser | 2400 | What one organiser may have booked within the days ahead, all bookings together |
| People it holds | not given | For information only |

An invitation is **declined as a whole** when any of its dates collides
with another booking or a blocked time, breaks a rule, has more than 500
dates within the days ahead, or lies entirely in the past or beyond the
days ahead. Events that repeat more often than hourly, extra dates with a
length of their own, and times without a time zone are declined too. The
organiser's event then shows the room as declined, with the reason (for a
collision, up to three of the dates); rescheduling the event to free dates
books it again. Someone not allowed to book gets no answer from the room.

### Looking after bookings

Give people access under **People with access**, as for a shared mailbox:

- **Read**: they see the room's calendar with every booking (title,
  times, location, organiser and attendees; no descriptions, attachments,
  links or alarms).
- **Write**: they also accept, decline and cancel bookings there (they
  cannot move them: the times stay the organiser's), and with **Wait for
  approval** they get a mail when a request waits (at most one an hour per
  event). Accepting a request that now collides with another booking is
  refused. They can also block a time with an event of their own (repairs,
  cleaning).

Everyone of the organisation sees when a room or equipment is busy, in
the free/busy view of their calendar program; nobody can hide this.
Invitations from outside the organisation (and from other organisations on
this server) arrive as ordinary mail in the room's inbox and are never
answered.

**Not tested with real programs yet:** the room pickers of calendar
programs (Apple Calendar's location search in particular). Rooms work
everywhere when added as an attendee by address.

## Out-of-office and filters

Every mailbox can sort its incoming mail and answer it automatically. The
person sets this up through the [account API](#the-mailboxs-own-account)
or in a mail program that can edit server filters (see below);
administrators set out-of-office and forwarding on the mailbox's page.
Filters run when mail arrives, for mail from outside and for mail between
mailboxes of this server, so an out-of-office reply also answers
colleagues.

- **Out-of-office reply:** on or off, a subject, the text, an optional first
  and last day, and how often the same sender gets it (once every 1 to 90
  days, 7 by default). It is sent only when the mailbox's address (or a
  forwarding address that delivers to it) is in To or Cc, and never to
  mailing lists, automatic messages, bulk mail, the empty sender,
  `MAILER-DAEMON`, `owner-…`, `…-request`, `LISTSERV`, its own address, or
  mail judged as spam. It goes only to senders whose address is confirmed:
  SPF passed for the sender's domain, or a DKIM signature of that domain
  passed (mail between mailboxes of this server always counts). Senders of
  domains without SPF or DKIM get no reply, so forged senders never receive
  one. Replies are signed for the domain and count against the mailbox's
  sending limit; when the limit is reached, or sending is blocked for the
  mailbox, no reply is sent (the mailbox is not blocked for it).
- **Forwarding:** every message also (or only) goes to another address.
- **Filters:** rules of conditions (from, to or cc, subject, mailing list;
  contains or is; all or any of them) and actions (move to a folder, mark
  as read, forward to an address, delete). The first rule that matches
  ends the list. At most 50 rules.

On the mailbox's page, the **Rules** group lists the filters. Each rule is
added and changed on a page of its own (`/rules/new`, `/rules/<place in the
list>`, with `?mailbox=<address>` for a mailbox the person manages), which
saves it as soon as it is added or changed; **Cancel** and the browser's
back button return to the list. Moving a rule up or down and deleting one
take effect at once too.

Mail judged as spam still lands in **Junk** unless a filter moves it
somewhere else; it is never forwarded and never answered. A filter that
fails, or a folder that no longer exists, keeps the message in the inbox:
filters never lose mail. Forwards and replies leave only once every
mailbox the message is for has stored it, so a message the sender has to
send again is never forwarded twice.

Forwarding by filters follows the same rules as forwarding addresses
(rewritten return address, the domain's hourly limit) and in addition:
they count against the mailbox's own hourly and daily limits, nothing is
forwarded while sending is blocked for the mailbox, at most 5 addresses per
message, never to the mailbox's own addresses, and not for mail that this
mailbox already forwarded once (two mailboxes that forward to each other
stop after one round). The activity log notes a message that was not
forwarded and says why.

**For someone who left:** open the mailbox, **Out-of-office and
forwarding**: set or clear an out-of-office reply and forwarding for it.
The activity log records it, and the person sees who set it. The web
interface shows whether an out-of-office reply is on (also in the list of
mailboxes), but not the text the person wrote, nor one written for the
mailbox by someone with the Manage right; it shows the text only when an
administrator set it. Saving there replaces what the person set up. There
you can also turn off **Filters of this mailbox may forward mail** (on by
default).

When the person's filters were written in a mail program, the web
interface shows that and offers to replace them.

### For a shared mailbox

Nobody signs in to a shared mailbox, so the people with the **Manage**
right on it set its out-of-office reply, forwarding and filters (see
[Give people access](#give-people-access)); administrators can too, as for
any mailbox.

- Through the account API, `?mailbox=<shared address>` on `/filters`,
  `/out-of-office`, `/forwarding` works on that mailbox instead of their
  own. The same works for a personal mailbox someone shared with them with
  **Manage** (for example an assistant who sets the boss's out-of-office
  reply). Whether someone may still do it is checked on every change.
- The filters run when mail for the shared mailbox arrives. The
  out-of-office reply comes from the shared address (or one of its own
  forwarding addresses), never from the address of the person who set it.
- **Read state:** a filter's "mark as read" has no effect in a shared
  mailbox: everyone there has their own read state, so new mail stays
  unread for everyone. Moving, deleting, forwarding and other flags work
  as usual.
- **In a mail program** that edits filters (below), sign in with your own
  address and password and enter the shared address as the user to act
  for (the setting is usually called *authorization*; the Sieve add-on for
  Thunderbird has it in its server settings). The program then shows the
  shared mailbox's filters.

### Filters with a mail program (ManageSieve)

Mail programs that can edit filters on the server connect to the mail
server name on **port 4190** with **STARTTLS** and sign in with the full
address and the mailbox password or an app password (with **Only allow mail
programs with app passwords** on, only an app password works). The
connection is encrypted before any password is sent.

In **Thunderbird** this needs the add-on **Sieve**. In its
settings for the account: server = the mail server name (for example
`mail.example.com`), port 4190, security **STARTTLS**, user name = the full
address, password = the mailbox password or an app password. Other programs
and phones that speak ManageSieve take the same settings.

- Scripts can test the tag of an address (`:user` and `:detail` with
  `require "subaddress"`, see [Addresses with a tag](#addresses-with-a-tag)).
- A mailbox keeps up to 10 filter scripts of at most 64 KB each; **one** of
  them is active at a time. The filters set through the account API or by
  an administrator are the script called `ownmail`.
- A script with a mistake is refused with the line and the problem; it is
  not saved, so the filters in use stay as they were.
- The active script cannot be deleted; switch to another one (or to none)
  first.
- Changing the password, revoking the app password or deleting the mailbox
  signs the program out at once. Three wrong passwords end the connection,
  and too many from one network hold back further tries for a while, as for
  IMAP.

## Forwarding

A forwarding address (**Add forwarding** on the domain's **Addresses**
page, or in the sidebar; each one has its own page at
`/admin/#/domains/<domain>/forwarding/<address>`) delivers to one or more mailboxes of this server or to outside
addresses, at most 50. **All other addresses** catches mail to every
address of the domain that has no mailbox or forwarding of its own.

Where the web interface asks where mail goes (**Deliver to** of a
forwarding address, **Forward to** of a mailbox or a filter), typing
suggests matching addresses: for administrators every mailbox and
forwarding address of the server, for the people with a mailbox the
mailboxes of their organisation. Pick one, or type any other address and
press Enter or a comma; each address shows as a chip, and Backspace in the
empty field removes the last one. Pasted lists separated by spaces, commas
or semicolons are split into addresses. A mailbox and a filter forward to
one address, so a new one replaces the old.

Mail forwarded to an outside address keeps its original sender in the
message, but the server uses a rewritten return address so that the
receiving server still accepts it; bounces come back and reach the original
sender. Mail judged as spam is not forwarded.

`postmaster@` and `abuse@` of every domain always receive mail: through a
forwarding address of that name if there is one, else into the domain's
first mailbox, else to the **postmaster address** from the settings. The
postmaster address may be outside (at another provider): then that mail is
forwarded to it like a forwarding address. Without one, that mail is held
back and [Server status](#server-status) warns.

### Addresses with a tag

Anyone can add a tag to an address after a `+`: mail to
`anna+shop@example.com` reaches `anna@example.com`. People use it to sort
mail with filters or to see who passed their address on. It works for
mailboxes, forwarding addresses and distribution groups alike
(`team+x@` goes where `team@` goes, under the group's rules for who may
write to it).

- An address set up with the whole name, tag included (a mailbox or
  forwarding address `anna+shop@`), wins. Otherwise the address without the
  tag; only when that does not exist either does **All other addresses**
  take the mail, if the domain has it.
- The tag stays on the message's recipient, so filters can look at it: in a
  filter script, `envelope :detail "to" "shop"` with
  `require ["envelope", "subaddress"]` (see
  [Filters with a mail program](#filters-with-a-mail-program-managesieve)).
- A mailbox may send from its own addresses with a tag (`anna+shop@`, and a
  forwarding address that delivers to it, with a tag), not from anyone
  else's.
- Only `+` separates the tag; the first `+` counts (`anna+a+b@` has the tag
  `a+b`).
- It is on for every domain. To refuse such mail, turn off **Take addresses
  with a tag** under **Addresses with a tag** in the domain's **Settings**.
  Changes are recorded in the activity log
  (`mail.domain.plus-addressing`). API:
  `PUT /api/mail/domains/{domain}/plus-addressing` with `{"on": false}`;
  MCP: `set_mail_domain_plus_addressing`.

### Addresses with non-Latin letters

Mail to and from addresses such as `jörg@example.de`, `δοκιμή@παράδειγμα.δοκιμή`
or `info@bücher.de` works:

- **Receiving:** senders with such addresses can write to every mailbox
  here. The message is checked like any other (SPF, DKIM, DMARC, spam
  checks, filters) and arrives unchanged; mail programs show the sender as
  sent.
- **Sending:** mailboxes can write to such addresses from mail programs,
  the browser and the API. When the receiving server does not take them,
  the message comes back at once for those recipients with a bounce saying
  that the receiving server does not accept addresses with non-ASCII
  characters (status 5.6.7); other recipients of the same message still
  get it. With a relay, the relay must take them.
- **Domains with non-Latin letters:** a domain can be added as
  `bücher.de`; it is kept and shown in the form DNS uses,
  `xn--bcher-kva.de`, and both spellings reach the same mailboxes. Enter
  the DNS records at your provider under that form, or under the name with
  the letters if the provider converts it.
- The addresses of mailboxes, forwarding addresses and groups here stay
  Latin letters, digits and `.!#$%&'*+/=?^_{|}~-` (the domain may have
  other letters as above). Forwarding to an outside address with
  non-Latin letters in the part before the `@` is not possible yet.

### Distribution groups

A forwarding address that delivers to several mailboxes is a distribution
group. **Who may write to this address** limits who can send to it:

- **Anyone** (default): also people outside the organisation, for example
  customers.
- **Only addresses of this organisation.**
- **Only its members:** the addresses it delivers to (and their forwarding
  addresses, or a member sending as a shared mailbox), also outside ones.
- **Only chosen senders:** the addresses and whole domains listed under
  **Who may write** (at most 100), also outside the organisation, for
  example a partner company. A domain lets every address of it write.

Mail from anyone else is refused with "This address accepts mail only from
certain senders". Mail arriving from outside must pass the sender checks of
exactly the sender's domain (SPF or signature), so faking a member's or a
chosen sender's address does not get through. Only the
address written to is checked, not groups it forwards to. Not available for
the catch-all.

**Moderators** (optional, for every choice but **Anyone**, at most 20):
people of the organisation who decide on mail from anyone else instead of
it being refused.

- Mail from outside that the address would refuse is taken and waits; the
  sender is not told, neither now nor later. Each moderator gets a short
  mail ("Mail to … waits for you"), at most once an hour per address.
- Under **Waiting for you** on their account page, moderators read the
  text and **Let through** (it goes to everyone the address delivers to
  then, as if it had just arrived) or **Discard** it. What one moderator
  decides counts for all. When a mailbox the address delivers to is full,
  letting it through says so and the message keeps waiting; let it
  through again once there is room.
- Mail nobody decides on is removed after 7 days. At most 100 messages
  wait per address, and 10 from one sender; beyond that, more mail is
  dropped without a word. Mail judged as spam does not wait: when nobody
  else would get it, it is refused, so its sender is told.
- Mail from mailboxes of this server that the address does not take is
  still refused, so the person sees it at once.
- Waiting mail is kept in the mail data and is part of backups.

**Hide from the address book** keeps the address out of the organisation's
**Directory** address book.

## Archive

A domain can keep a copy of every message that reaches or leaves one of
its mailboxes (**Archive** in the domain's **Settings**), for example for
record-keeping rules (in Germany often 6 or 10 years). The copies are kept
apart from the mailboxes: deleting a message, a folder or the whole
mailbox does not touch them, and they don't count against any mailbox's
storage.

- **Keep copies for** 1 to 30 years, or **No copies**. Copies older than
  that are removed (checked once an hour). Changing the years applies to
  the copies kept so far too. With **No copies**, nothing new is kept and
  the copies kept so far stay until the time they were kept for is up; the
  same holds when the domain is deleted.
- **Keep everything for now** (hold): nothing is removed while it is on,
  also past its time, for example during a dispute.
- What is kept: every message delivered to a mailbox of the domain (from
  outside, from other mailboxes, through a forwarding address), exactly as
  stored, and every message a mailbox sends (in the webmail, mail programs,
  AI programs), exactly as it left, signed, with all its recipients. Mail
  sent as or on behalf of a shared mailbox is kept under the shared
  mailbox. Mail moved here from another server or put into a folder by a
  mail program is not, since it neither arrived nor left through the
  server.
- **Open the archive** searches by sender, recipient, subject or mailbox
  and by date; each message can be downloaded (`.eml`), and everything that
  matches as one zip file.
- Looking into the archive shows other people's mail, so it needs an
  administrator signed in with a password (never an access token or a
  connected program), and every search, downloaded message and download of
  all that match is recorded in the activity log (`mail.archive.searched`,
  `mail.archive.opened`, `mail.archive.exported`), as is every change of
  the settings (`mail.domain.archive`).
- Backups include the archive.

OwnMail keeps the copies unchanged and complete; whether that is enough
for the rules that apply to you is for you to check.

## Limits

| | Default |
|---|---|
| Storage per mailbox | 5 GB |
| Messages per mailbox | 100 per hour, 500 per day (at most 10 000 and 100 000) |
| Messages per domain | 300 per hour |
| Size of a message | 50 MB |
| Recipients of a message | 100 |
| Mailboxes with access to one mailbox | 100 |

Administrators change the limits of a mailbox with **Limits** on it. One
message counts once, whatever the number of recipients.

A message nested more than 20 levels deep (attachments inside attachments)
or with more than 500 parts is delivered whole, but mail programs see
everything below that as one attachment, and searching on the server does
not look into it.

Searching on the server (in mail programs over IMAP, over JMAP and from AI
programs) uses a search index: it finds whole words and beginnings of
words, without case and accents, in the subject, the sender and
recipients, attachment names and the text. New mail is in it within
seconds. Details: [Groupware.md](Groupware.md#searching).

### Nearly full mailboxes

When a mailbox with a storage limit uses 90 % of it, OwnMail puts one
short mail into its inbox, from `no-reply@<mail server name>`, saying how
much it uses, that new mail is refused once it is full, and how to make
room. It is sent once: not again while the mailbox stays nearly full, also
not after a restart. Only when the mailbox has room again (below 85 % of
its limit, for example after deleting mail or with a larger limit) and then
gets to 90 % once more does it get another. The mail goes straight to the
inbox, past the mailbox's filters and forwarding. A mailbox so full that
even this short mail does not fit gets it once there is room for it.
Mailboxes without a storage limit never get it.

The mail server looks at every mailbox once a minute and right after a
limit changes. Until then, and in the mail itself, the mailbox's own page
at `https://<mail server name>/` shows a notice while it is nearly full or
full. Administrators see **Nearly full** or **Full** next to the mailbox
in the list of its domain, on its page and in the sidebar.

When a mailbox is full, mail to it is refused with a temporary error:
the sending server tries again for a while and then returns the message to
its sender. This also holds when the mailbox is one of several the
message goes to, for example behind a forwarding address or group: then
the whole message waits, so nobody's copy is lost. Calendars and contacts
cannot save new entries either.

### Blocked from sending

When a mailbox hits its hourly limit three times in a day, or signs in from
more than ten different networks in an hour, the mail server stops it from
sending (receiving goes on) and the activity log says so. Only an
administrator can allow it to send again, with **Allow sending** on the
mailbox. Change its password first if it may have been stolen.

## Server status

**Server status** shows whether the mail service runs with the latest
changes, the connections it accepts, the certificate and the mail waiting
to be sent, and under **How the mail server is doing**, looked up the way
other mail servers see it:

- the mail service runs with the current settings,
- the mail server name points at this server's addresses,
- the mail server name has an SPF record that allows this server
  (`v=spf1 a -all`, or `a` added to an existing one): bounces and mail
  forwarded to other servers are sent under that name,
- each address of the server has the mail server name as reverse name,
- connections to port 25 of other mail servers get through,
- the certificate is valid,
- every port is listening (another mail program may hold one),
- postmaster mail has somewhere to go,
- no blocklist refused to answer this server in the last 7 days,
- the server's public addresses are not on the blocklists receivers
  commonly use (Spamhaus, SpamCop, PSBL, Mailspike; see
  [Checking delivery](#checking-delivery)),
- mail programs, calendars and contacts can connect to the mail server
  name securely.

### Outgoing mail

Mail to other servers that could not be delivered yet waits in a queue and
is tried again by itself (after 5, 15 and 30 minutes, 1 and 2 hours, then
every 4 hours) for up to 5 days; then the sender gets a notice that it was
not delivered. **Outgoing mail** (in the sidebar, also linked from the
start page when many messages wait and from the number on Server status)
lists what waits: from whom, to whom, since when, how often it was tried,
the next try and what the receiving server answered last. Never the
content. Above the list, the domains the mail should go to, each with the
number of messages.

- **Try again now** sends one message at once; **Try all again now** next
  to a domain sends all its waiting mail, for example after the receiving
  side fixed a problem.
- **Remove** takes a message out of the queue; it is not sent. Choose
  whether the sender gets a notice that it was not delivered (on by
  default).

Administrators of the whole server see every message; administrators of
some domains see the messages sent from their domains, with the full
recipient addresses (forwarded mail and the server's own delivery
reports only show to administrators of the whole server). Access tokens
may read the list; trying again and removing need a password sign-in or
a token with write access, and are recorded in the activity log.

Every log line about a message names its queue id (`queue_id`) and the
recipient's domain (`domain`), from `mail queue: queued` through
`deferred`, `delivered`, `bounced`, `retry now` and `removed`, so one
message can be followed with `grep <queue id>`.

API: `GET /api/mail/queue`, `POST /api/mail/queue/{id}/retry`,
`POST /api/mail/queue/retry-domain` with `{"domain": "…"}`,
`POST /api/mail/queue/{id}/remove` with `{"bounce": true|false}`. MCP:
`list_mail_queue` (reading only).

### Reachable from outside

From the inside, the server cannot see whether its ports can be reached
from the Internet: a firewall at the server or the hosting provider, a
port not passed on by Docker or a provider that blocks incoming port 25 all
look fine from here, and the first sign is mail that never arrives. The
section **Reachable from outside** asks a checking service on another
machine to connect to the mail server name, separately over IPv4 and IPv6:

- port 25 (mail from other servers): it answers, greets with the mail
  server name, offers encryption, and the certificate fits;
- ports 465 and 993 (sending and reading in mail programs): encryption
  works and the certificate fits;
- ports 587 and 4190 (sending and filters in mail programs): encryption is
  offered, and the certificate fits;
- port 443 (the administration and setting up mail programs).

Each port is **Reachable**, **Refused** (nothing listens, or a firewall
refuses it), **No answer** (a firewall drops it) or **Doesn't fit**
(another program answers, the name or the certificate is wrong), with a
sentence about what to check: the firewall, the port forwarding or the
hosting provider.

When mail from other servers arrives through a relay
([Receiving through a relay](#receiving-through-a-relay)), nothing
connects to port 25 of this server, so a refused or unanswered port 25 is
shown as **Not needed**, with the relay's name and nothing to check. With a
relay that is only a backup, this server stays the first stop for mail and
port 25 is still needed; the sentence then adds that the backup keeps mail
until the port can be reached. The result always follows the current relay
setting, also for a check made before it changed.

The check runs only when an administrator who manages the whole server
presses **Check from outside**, and only when a checking service is set
under **Settings → Sending → Checking service for the ports** (an
`ownmail probe` on a machine you run, see
[Reference.md](Reference.md#ownmail-probe); there is no default service
yet). Access tokens can read the last result (`GET /api/mail/reach`) but
not start a check. What the checking service sees:

- the mail server name and a random token, nothing else;
- the token at `https://<mail server name>/.well-known/ownmail-probe/<token>`,
  which OwnMail serves only while the check runs, so the service knows
  the request came from this server;
- whatever its connections to the ports above show: the greeting, whether
  encryption is offered, and the certificate. It answers with a state per
  port only, never with text from the server.

The last result is kept and shown with the time and the name it was for.
`-reach-check=false` turns the check off for good ([Reference.md](Reference.md#flags-of-ownmail-serve)).

### Mails to administrators

When something needs an administrator, OwnMail sends them a mail instead
of waiting until someone opens the administration. The administrators of
the whole server get one when:

- the mail server's certificate expires in less than 14 days (it is
  renewed well before, so renewing failed) or has expired,
- the server's disk is nearly full: below twice the free space the mail
  service needs to accept mail (1 GB), and again once it refuses new mail,
- a backup failed (one cut off because OwnMail stopped is not: it runs
  again after the start),
- a place for backups had no backup that worked for longer than its set
  number of days,
- a public address of the server is on a blocklist (not while mail goes
  through a relay, see [Checking delivery](#checking-delivery)),
- the mail server name's own records (its A/AAAA records and its SPF
  record) are missing or have another value,
- the reverse name of the server's IPv4 address is no longer the mail
  server name (providers sometimes reset it when a server moves or is set
  up again; not while mail goes through a relay, and a wrong IPv6 name
  only shows on the status page, since mail then goes over IPv4),
- connections to port 25 of other mail servers no longer get through (not
  while mail goes through a relay),
- the relay cannot be reached or refuses the sign-in, usually because the
  password is wrong or expired (it signs in without sending anything, like
  **Test connection**),
- mail to other servers piles up: more than 50 messages wait, or one has
  waited longer than 12 hours,
- a port of the mail service does not work (another program holds it, or
  OwnMail was started with other settings).

These are the problems [Server status](#server-status) shows, and like the
DNS records of a domain each is mailed only once two checks in a row found
it, so a relay that is down for a few minutes sends no mail. A check that
could not tell (a lookup failed, the mail service did not answer) counts
for nothing. The mail server name's records and reverse name are checked
every 6 hours, port 25 every 3 hours, the relay, the queue and the ports
every hour.

About a domain, its administrators get one too (and those of the whole
server) when:

- a mailbox was stopped from sending because it behaved as if its
  password was stolen (see [Limits](#limits)),
- DNS records the domain needs are missing or have another value, in two
  checks in a row; each active domain is checked every 6 hours, and a
  check whose lookups fail counts for nothing. Of the recommended records,
  those for encrypted delivery (`mta-sts` and `_mta-sts`) and the
  domain's [own name for mail programs](#own-name-for-mail-programs)
  count once they were found right: when they go missing or change
  afterwards, that is mailed too. Recommended records never entered stay
  quiet. OwnMail remembers which were right while it runs; after a start
  a record has to be found right once more before it counts,
- the certificate of the domain's
  [own name for mail programs](#own-name-for-mail-programs) expires in
  less than 14 days or has expired,
- other servers reported that they could not deliver to the domain
  encrypted: at least 3 connections and one in twenty in the reports of
  the last three days (see
  [reports about encrypted delivery](#encrypted-delivery-mta-sts)).

The mail comes from `no-reply@<mail server name>` to each administrator's
e-mail address, with a link to the page that shows more. What is found at
the same time comes in one mail. While a problem lasts, the mail is sent
again once a week; when it is over, no mail is sent, and if it comes back,
a new one is. OwnMail looks every hour, right after each backup and when a
mailbox is stopped from sending. Each mail sent is listed under
**Activity**. No mail goes out while the mail server name is not set.

These mails go out through the server's own outgoing mail. When outgoing
port 25 or the relay is what broke, a mail to an address on another server
waits in the queue like any other mail and arrives only once sending works
again (or goes back after 5 days). Administrators whose address is a
mailbox on this server still get it at once. **Server status** shows the
problem anyway, and the start page warns once more than 50 messages wait,
so it is seen on the next visit. For warnings that must reach you while
sending is broken, use an address on this server as your sign-in address.

Each administrator turns the mails off or on for themselves under
**Mails about problems** in the account menu (the round button with their
initials at the bottom of the sidebar); the list of administrators shows
who gets them. Turning them off needs a sign-in with a password, not an
access token.

## Mail traffic

The **Overview** shows under **Mail traffic** how much mail flowed in the
last **24 hours** or **7 days**, with a chart of received and sent mail per
hour. The counts are the whole server's, so only administrators of the
whole server see them:

- **Received:** messages from other servers that were accepted, counted
  once per message however many mailboxes got it.
- **Sent:** recipients on other servers the mail was delivered to. Below
  it, how many recipients could not be reached in the end (a bounce went
  back to the sender).
- **Turned away:** recipients and messages refused for good: unknown
  addresses, mail the sender's domain asks to refuse, dangerous
  attachments, a sender that cannot be read, servers on a spam list.
- **Junk:** received messages that went to the Junk folder.

Only numbers are kept, per hour, for 8 days: no addresses, senders or
content. Mail held back the first time by **Hold back first mail from
unknown servers** is not counted as turned away (most senders try again
and their mail is then counted as received); the API and the AI programs
report it on its own as `greylisted`, and messages sent from mail programs
and the web as `submitted`. The numbers are written every minute, so they
survive a restart.

## Checking delivery

Whether mail from a domain lands in the inbox elsewhere depends on how
other servers see it. Two checks look at it from outside:

- **A test message.** A domain's **Settings** → **Delivery check** →
  **Send a test message** sends a short message from
  `ownmail-check-<random>@<domain>` to a checking service that answers
  automatically, by default `check-auth@verifier.port25.com`. The message
  goes out like any mail of the domain: signed with its key, from this
  server or through the relay. The answer comes back to that address
  within a few minutes (the mail server takes it in itself, no mailbox
  needed, ahead of a catch-all) and the section shows what it says:
  whether the message came from a server the domain allows (SPF), whether
  its signature was valid (DKIM), whether it followed the domain's rules
  against forged mail (DMARC), the name of the sending server and the
  spam filter's verdict, with the whole answer to open below. An answer
  only counts for the test message sent last, so nobody can make one up;
  answers are kept for 30 days, at most 20 per domain. Without an answer
  after 15 minutes the section says so. Administrators of a domain can
  check it; an access token needs access "write". Another service that
  answers the same way can be set under **Settings** → **Sending** →
  **Checking service for test messages**. With the API: `POST` and `GET
  /api/mail/domains/{domain}/deliverability`; for AI programs the tools
  `check_deliverability` and `get_deliverability_check`.
- **Blocklists.** [Server status](#server-status) looks the server's
  public addresses up in Spamhaus (the list set under
  [Spam checks](#spam-checks), so a Data Query Service key is used here
  too), SpamCop, PSBL and Mailspike (IPv6 addresses only in Spamhaus),
  at most every 30 minutes. A listed address is shown there and mailed
  to the administrators of the whole server; each list's website tells
  why an address is listed and how to have it removed. While mail goes
  through a relay, receivers do not see these addresses, so a listing is
  only shown.

## Sending through a relay

When the hosting provider blocks outgoing port 25 and does not unblock
it, mail can go through another mail provider's server instead (a relay or
smarthost, for example a transactional mail service). Under **Settings** →
**Sending** → **Relay for outgoing mail** → **Change**, enter its server,
port, user name and password. **Test connection** connects and signs in
without sending anything; **Save** sends all mail to other servers through
it from then on, **Send directly** goes back to port 25.

- The connection is always encrypted and the relay's certificate is
  checked: port 465 starts encrypted, any other port (usually 587) must
  offer encryption, or nothing is sent.
- Mail stays signed with each domain's own key. Add the relay provider's
  servers to the **SPF record** of each domain, as the provider describes
  (usually an `include:`), or receivers may treat the mail as spam.
- When the relay cannot be reached or refuses the sign-in, mail waits in
  the queue and is tried again, as with any server that is down, for up to
  5 days.
- The password is stored sealed and never shown again; it is kept when
  you change the port, but enter it again for another server or user name.
- Only an administrator of the whole server signed in with a password can
  set or test the relay, never an access token: a relay sees every
  message sent out. With the API: `mail_relay` in `PUT /api/settings`
  (`{"host": "", …}` removes it) and `POST /api/settings/relay/test`.

Server status then shows the relay instead of the port 25 check.

### A relay for one domain

A domain can send through a server of its own instead, for example when
its mail provider asks that the domain's mail goes through the
provider's server. On the domain's **Settings** → **Server for outgoing
mail** → **Set up**, enter the server, port, user name and password, test
the connection and save. **Stop using it** lets the domain's mail go out
like that of the other domains again.

- Which mail is the domain's: mail its mailboxes send (also from mail
  programs and the mailbox page), and mail sent with an address of the
  domain as sender, for example from a forwarding address with a sender of
  the domain. Mail forwarded from outside with a rewritten sender,
  delivery reports, bounces and out-of-office replies keep using the
  server-wide setting (the relay above, or directly), and so does the
  mail of every other domain.
- The same rules hold as for the server-wide relay: always encrypted with
  a checked certificate, the password stored sealed and never shown
  again, kept only for the same server and user name. Add the domain's
  relay to the SPF record of that domain as its provider describes.
- Administrators of the domain may set it, also those who manage only
  some domains: it only changes the path of that domain's own mail. As
  for the server-wide relay, only a person signed in with a password can
  set or test it, never an access token; tokens with access "read" see
  the server and port. With the API: `PUT /api/mail/domains/<domain>/relay`
  (`{"host", "port", "username", "password"}`; `{"host": ""}` removes
  it, a password left out keeps the saved one) and
  `POST /api/mail/domains/<domain>/relay/test`. The domain's answer has
  `relay` (`null` without one, never the password).

## Receiving through a relay

When incoming port 25 can't be reached (at home, where many internet
providers block it, on hosts that block it, or on an address with a poor
reputation), another mail server can receive the mail for your domains and
hand it on to OwnMail. The same works for a **backup MX**: a second server
that keeps mail while OwnMail is down and delivers it later.

Under **Settings** → **Receiving** → **Relays for incoming mail** →
**Change**, add each relay:

- **Name**: what you call it, shown on Server status and in the log.
- **Addresses it connects from**: the addresses or networks your relay
  provider gives, one per line (`203.0.113.25`, `203.0.113.0/24`,
  `2001:db8::/48`). Only these may hand on mail. Networks wider than `/16`
  (IPv4) or `/32` (IPv6) are refused: anyone in them could claim any sender.
- **Its server names for the MX records** (optional): the names your
  domains' MX records point to for this relay.
- **Only as a backup**: OwnMail stays the first MX; the relay follows.

Two ways to set it up:

- **Relay only**: the MX records point to the relay. It delivers to
  OwnMail on another port, because port 25 can't be reached: start OwnMail
  with `-smtp-relay :2525` (`OWNMAIL_SMTP_RELAY`, see
  [Reference.md](Reference.md#flags-of-ownmail-serve)) and tell the relay to deliver to
  `<mail server name>:2525`. That port only accepts connections from the
  relays' addresses, and only encrypted (STARTTLS).
- **Backup MX**: OwnMail stays `MX 10`, the relay is `MX 20` and
  delivers on port 25 later. Connections on port 25 from a relay's
  addresses are handled the same way as on the relay port.

What changes for mail from a relay:

- **The real sender is judged.** OwnMail reads the client's address and
  name from the topmost `Received` field the relay added (also from
  common formats of Postfix, Exim, qmail, Microsoft and Gmail), and uses
  it for SPF, the lists of known spam senders, the reverse name and the
  spam score (also the name the sender greeted the relay with, never the
  relay's own). Fields further down may be forged and are never read; the
  relay's own extra hops (its content filter on its loopback address, a
  second server of the same relay) are passed over. When the field can't
  be read, the relay's own address is judged and the log says so.
- **Almost nothing is refused after the relay took it.** A refusal would
  make the relay send a bounce to a sender who is usually forged. Mail that
  would be refused from a direct connection (a listed sender, a DMARC
  policy that asks to reject it, a forged own domain) goes to **Junk**
  with the reason `relay-refused`. Mail with a dangerous attachment or
  known malware is **held back** by the server instead: it goes into no
  mailbox, and **Filtered mail** shows it as held until an administrator
  releases it into the recipient's Junk or deletes it (after 30 days it
  is deleted by itself). Mail sent to your server directly is still
  refused for this, so its sender learns about it, and so is mail from a
  relay that no mailbox would get (only forwarding addresses or groups).
  Unknown recipients are still refused right away, so a relay that checks
  recipients first never takes them. Mail that would be kept nowhere is
  still refused, as for mail sent directly: spam that only forwarding
  addresses or moderated groups would get (they never pass spam on),
  mail to a group from a sender the group doesn't accept, mail that has
  gone around in a loop, and mail that has passed through too many
  servers. When a mailbox is full, the relay is asked to try again later.
- No greylisting (the relay tries again anyway), and the limit of
  connections per address doesn't count the relay: it hands on the mail
  of many senders.

The **DNS records** of each domain follow the relays: with a relay only,
the MX records point to the relay's server names, and the SPF record names
the mail server with `a:<mail server name>` (an `mx` no longer covers it);
as a backup MX, `MX 10 <mail server name>` and `MX 20` for the relay. The
encryption policy (MTA-STS) lists every MX host, so senders that follow it
deliver to the relay too. The mail server name keeps its address records
for mail programs. **Server status** says that incoming mail arrives
through the relays and on which port.

An incoming relay never sends mail for OwnMail; for that, see
[Sending through a relay](#sending-through-a-relay). Only an administrator
of the whole server signed in with a password can change the relays,
never an access token: a relay decides which sender OwnMail believes.
With the API: `mail_incoming_relays` in `PUT /api/settings` (a list of
`{"name", "networks", "mx_hosts", "backup"}`; `[]` removes them); access
tokens and MCP can read them.

## Spam checks

**Settings → Spam checks:**

- **Lists of known spam senders:** by default `zen.spamhaus.org` (**Use the
  recommended list**). Mail from a server Spamhaus lists as a spam source
  is refused; a listing on any other list adds points towards Junk. You can
  **Use my own lists** or **Don't check**. Spamhaus answers queries from
  large public DNS resolvers with a refusal; Server status shows it when
  that happens. With a free Spamhaus key, enter
  `<key>.zen.dq.spamhaus.net`: the key is stored encrypted and only shown
  masked. Senders connecting over IPv6 are looked up too (lists that only
  know IPv4 addresses simply find nothing).
- **Points for Junk** (1–50, default 5): every sign of spam adds points
  (failed sender checks, suspicious content, a sending server without a
  proper name: one that greets with a made-up name or with this server's
  own name, or whose address has no name pointing back to it). Mail with at least this many
  points goes to the Junk folder and is not forwarded to outside addresses.
  When no mailbox of this server would get it (an address that only
  forwards elsewhere, or a group whose mail waits for moderators), it is
  refused instead, so its sender learns it did not arrive.

**Learning from Junk.** Every time someone moves a message into Junk (in
the webmail with **Junk**, or in any mail program), OwnMail learns it as
spam; moving one out of Junk (**Not junk**, or into any folder except the
trash) learns it as wanted mail. Once a mailbox has learned at least 30 of
each, mail for it is judged by what it learned: mail like its spam gets
points up to the full **Points for Junk** and goes to Junk; mail like its
wanted mail loses points and stays in the inbox. Until then the mailbox
uses what all mailboxes of the server taught together, once that is 30 of
each. Only the person's own moves count, not filters. What is learned is
kept as counts of scrambled words, never the words themselves; deleting a
mailbox deletes what it learned. Each message shows what was learned in
the header field `X-Ownmail-Learned`. On a mailbox's page, **Spam filter**
shows how many spam and wanted messages it learned from, and **Start over**
makes it forget them (recorded in the activity log).

**Filtered mail.** When someone says a message never arrived, the domain's
**Filtered mail** page (in the sidebar) lists the mail to the domain that
was refused (listed sender servers, dangerous attachments, DMARC, forged
own addresses, …), was held back, or went to a mailbox's Junk in the last
30 days: when, from whom, to whom, the subject and why. Never the content:
refused mail is not kept. Search by sender, recipient or subject. **Move
to inbox** moves a message out of the mailbox's Junk, which also teaches
its filter that such mail is wanted.

*Held back* is mail with a dangerous attachment or known malware that came
through a [relay](#receiving-through-a-relay): the relay had accepted it
already, so it can't be refused. The server keeps it apart, in no mailbox,
and nobody can open it there. For each recipient:

- **Release to Junk** puts it into the recipient's Junk folder, with
  "[Dangerous attachment]" in front of its subject (in the language the
  person chose). Do this only when you are sure the message is wanted:
  opening the attachment can harm the computer it is opened on. When the
  mailbox is full, the message stays held.
- **Delete** deletes it for good; the sender is not told.

Held mail that nobody releases or deletes is deleted after 30 days, with
its line in the list. A domain keeps at most 1,000 held messages; beyond
that, the relay is asked to try again later, so release or delete held
mail to make room. Held mail is part of
backups that include mail (also when single mailboxes are left out).

Since the page shows other people's subjects, it needs a password sign-in
(no access token), domain administrators see only their domains, and every
look, every move, release and delete is recorded in the activity log. API:
`GET /api/mail/domains/{domain}/filtered?q=&cursor=`,
`POST …/filtered/{id}/to-inbox`, `POST …/filtered/{id}/release`,
`DELETE …/filtered/{id}` (held mail only),
`GET`/`DELETE /api/mail/mailboxes/{id}/learned`.
- **Hold back first mail from unknown servers** (off by default): the first
  message from a server that cannot show it may send for its domain is
  accepted only when it tries again. Real mail servers do, so such mail
  arrives some minutes later; much spam never comes back.
- **Lists of known malware** (off by default): attachments of mail that
  comes in and of mail your mailboxes send are compared with lists of
  files that virus scanners know as malware. Only a fingerprint (checksum)
  of each attachment is sent to a list, never the mail. Mail with known
  malware is turned away; with an attachment a list only finds suspicious,
  it gets points towards Junk. Choose one or both:
  - **Team Cymru**: free for private and other non-commercial use;
    businesses need an agreement with Team Cymru.
  - **Spamhaus**: needs a paid Spamhaus subscription. It uses your Spamhaus
    key from **Use my own lists** (`<key>.zen.dq.spamhaus.net`); without
    one it cannot be chosen. If Spamhaus refuses the queries (for example
    because the subscription does not include this list), Server status
    shows it.

**Attachments that are refused.** Programs, scripts, installers,
shortcuts, disk images, help files and Office files with macros are
refused by their name and by what they are, also when renamed or packed
into zip, gzip or tar archives (up to 3 archives deep). So are web pages
attached to a mail that save a file when opened, SVG pictures with
scripts, PDFs that start a program, and archives with a password that
hold another archive. Some attachments only count towards Junk: archives
with a password, attached web pages that ask for a password, PDFs with
scripts and documents that load parts from the internet. The same rules
apply to mail your mailboxes send: the mail program, the webmail or your
own program gets an answer naming the attachment, and nothing is sent.

Mail that claims to come from one of your own domains but was not sent by
its servers (no passing SPF or signature) is refused. So is mail from other
servers whose sender (the From line) cannot be read, because it could hide
such a claim.

What each check adds is listed in [Architecture.md](Architecture.md#filtering).

## Moving mail in and out

Each mailbox has **Import mail** and **Download all mail** (under **Moving
mail** on its page). Both are noted in the activity log.

### Bring mail from another account

1. Choose **Import mail** at the mailbox (a page of its own), then **From
   another mail account**.
2. Enter the user name (usually the full address), the password and the
   incoming mail server your provider names for mail programs (for
   well-known providers it is filled in from the address). Keep the
   encrypted connection (port 993) unless the provider says otherwise.
3. **Check the account:** OwnMail signs in and lists the folders with the
   number of messages and their size, and whether they fit into the
   mailbox. Nothing is copied yet. Untick folders you don't want; junk and
   deleted mail are left out unless you switch them on. Folders of other
   people's or shared mailboxes the account could open at the old server
   (often under `Shared/` or `Other Users/`) are not its mail and are
   never listed or copied: give access to those mailboxes here instead.
4. **Start copying.** The import runs on the server; you can close the page.
   The mailbox shows its progress, what was copied, skipped as already there
   or not copied, and the messages that were left out with the reason.

The old account is only read: its messages stay unread there and nothing is
deleted. The password is used while copying and never saved, so an import
that was **paused** (the provider limits downloads per day; Gmail allows
about 2.5 GB a day) or **interrupted** (OwnMail was restarted) asks for it
again under **Continue** and goes on where it stopped.

Providers:

- **Gmail:** needs an *app password*: turn on 2-step verification in your
  Google account, then create one under Security › App passwords and enter
  it instead of your password. Google Workspace administrators can forbid
  this. Server `imap.gmail.com`. Large Gmail accounts are better moved this
  way than with Takeout (no file size limit, can be repeated).
- **Yahoo:** also an app password (Account security), server
  `imap.mail.yahoo.com`. **iCloud:** an app-specific password from
  account.apple.com, server `imap.mail.me.com`.
- **IONOS, Strato, GMX, web.de and others:** the normal password usually
  works; some (GMX, web.de) need access by mail programs turned on in their
  settings first.
- **Microsoft 365 and Outlook.com are not supported yet:** they only allow a
  sign-in through Microsoft's own page. Export the mail as a file, or move it
  with a mail program that has both accounts.

### Bring mail from a file

Choose **From a file** and upload a `.mbox`, `.eml` or `.zip` of those (up to
20 GB). The file is sent in parts; if the connection breaks, the upload goes
on where it stopped; stay on the page until it is done (leaving it stops the
upload). OwnMail then reads the file and shows the same folder overview. A
file that was read but not started yet stays in the mailbox's list of
imports; **Choose folders and start** there opens the folder overview again.

- **Google Takeout:** at takeout.google.com select only *Mail*, choose the
  **.zip** format (not .tgz), download it and upload the zip. Gmail labels
  become folders; mail without a label goes to Archive.
- **Thunderbird:** right-click a folder and export it (with the ImportExport
  add-on) as `.mbox`, or put the `Mail`/`ImapMail` folder of your profile into
  a `.zip`: subfolders are recognised.
- **Apple Mail:** Mailbox › Export Mailbox, then compress the exported
  folder into a `.zip`.
- A `.zip` from **Download all mail** brings back every folder with its
  read and flagged state, and includes Junk and Trash.

### Moving a domain here (cutover)

1. Add the domain and create the mailboxes; leave the MX record pointing at
   the old provider for now. Use **Receive mail here now** if you want to
   import before the MX record moves.
2. Import each mailbox from the old account.
3. Switch the MX record to this server (see [Set it up](#set-it-up)) and set
   up the mail programs.
4. A day later, run the same import again: only mail that arrived at the old
   provider in between is copied; what is there already is skipped.

### Download all mail

**Download all mail** gives one `.zip` with a `.mbox` file per folder and a
list of the folders. Thunderbird (ImportExport add-on), Apple Mail and most
mail programs can open the `.mbox` files; OwnMail imports the zip back
without loss. One download per mailbox runs at a time.

The zip also holds the mailbox's calendars (`calendars/<name>.ics`) and
address books (`contacts/<name>.vcf`). Importing the zip into a mailbox
brings back the mail only; import the calendar and contact files through
the account API.

## New server address: warm it up

Large providers judge new addresses by their history. For the first weeks,
send moderate amounts of mail that people expect and answer, check the
blocklists Server status mentions, send a test message from each domain
(see [Checking delivery](#checking-delivery)), and keep the DMARC record at `p=none`
until everything is signed correctly. Raise it to `p=quarantine` later.

## Administrators

**Administrators** lists everyone who can sign in to the administration
(`/admin/`). **Add administrator** asks for an e-mail address, an initial
password and what they manage; each administrator changes their own
password with **Change password**.

There are two kinds of administrators:

- **The whole server:** every domain, mailbox and setting. Everyone who was
  an administrator before this choice existed stays one of these.
- **Only some domains** (for example one customer's): they choose the
  domains when adding someone, or later with **Change domains** on the
  administrator's row. Such an administrator sees only these domains with
  their mailboxes, forwarding, records and organisations, and manages them
  as anyone would: mailboxes, passwords, app passwords, forwarding,
  sharing, out-of-office, AI access, moving mail in and out. Domains they
  don't manage, and everything in them, don't exist for them: asking for
  one answers "not found", the same as for a domain that isn't there.
  What stays with administrators of the whole server: adding and deleting
  domains, turning on receiving before the domain's mail points here,
  raising limits or removing the quota, letting a blocked mailbox send
  again, restoring from backups, and everything about the server itself
  (other administrators, settings, server status, mail traffic, spam
  checks, backups, updates, the activity log). The sidebar shows them only their domains.

Some details for administrators of some domains:

- **Forwarding and aliases** may deliver to an address in another domain
  on this server, as to any address outside; that gives no access to the
  other domain.
- **Organisations** they see are the ones with one of their domains (and
  ones without domains they made themselves), listing only their domains.
  They rename or delete an organisation, or put a domain into it, only
  when all its domains are theirs, since the mailboxes of an organisation
  share an address book and calendars. Giving access to a shared mailbox
  or booking a room works only for mailboxes in their domains.
- **Access tokens** they make, and programs they connect by signing in,
  act as them: the same domains and nothing more. A change of their
  domains takes effect at once, also for their tokens, programs and open
  sessions.
- The last administrator of the whole server cannot be removed or limited
  to some domains, and nobody changes what they manage themselves. A session ends after 3 days without use and after 30 days in
any case. Wrong passwords hold back further tries for 15 minutes: after 5
for one address from one client, or 50 for one address from all clients
together; a client with many wrong tries for different addresses is
answered "too many attempts" for further wrong ones, but a right password
still signs in. These counts survive a restart. A lost password is reset on the
server, see [Reference.md](Reference.md#lost-the-admin-password).

### Two-factor sign-in

Each administrator can ask for a second step after the password: a code
from an authenticator app on their phone (Google Authenticator, Microsoft
Authenticator, Aegis, or a password manager that shows sign-in codes).
Someone who learns the password still cannot sign in.

- Turn it on under **Two-factor sign-in** in the account menu (or with the
  button next to your own row in **Administrators**): **Set up** shows a
  code to scan and the key to type in by hand; enter the 6-digit code the
  app shows and choose **Turn on**.
- You then get **ten backup codes**, shown only this once. Each one signs
  you in one time instead of a code from the app; keep them apart from your
  phone. **New backup codes** replaces them (the old ones stop working).
- From then on, signing in asks for the code after the password. Codes
  from the app change every 30 seconds and each works once; wrong codes are
  held back after 5 within 15 minutes. The step must be finished within 5
  minutes of the password.
- **Turn off** needs a code from the app or a backup code too, so a
  computer left signed in is not enough. Setting it up, turning it off and
  new backup codes only work when signed in with a password, never with an
  access token.
- **Access tokens are not affected:** programs using one keep working
  without a code. Programs connected by signing in ask for the code when
  they are connected, not afterwards.
- **Lost the phone and the backup codes?** `ownmail admin reset-password`
  on the server sets a new password and turns two-factor sign-in off for
  that administrator.

The app's key is stored encrypted with the server's `secret.key`; without
that file nobody with two-factor sign-in can sign in until it is reset on
the command line. Backup codes are stored only as fingerprints.

Administrators can set any mailbox's password, and with it read the
mailbox and its calendars and contacts; they can also download all of its
mail, calendars and contacts. Mailbox owners should know this.

**Activity** lists what was changed, by whom (an administrator, a mailbox
through its own account, or the mail service), and what the mail service
reported (a blocked mailbox, an import that finished, mail that was not
forwarded). It never shows passwords or message contents.

## Administration API

Everything in the web interface is also available under `/api/`. Sign in
with `POST /api/session` and `{"email", "password"}`; the answer sets a
session cookie. With two-factor sign-in on, it answers `202` with
`"code": "two_factor_required"` and a short-lived cookie instead; finish
with `POST /api/session/two-factor` and `{"code"}` (a code from the app or
a backup code), which sets the session cookie. Every changing request with the cookie needs the header
`X-Ownmail-Request: 1`. [CONTRIBUTING.md](../CONTRIBUTING.md#run-it-locally) has a short
example. Errors are `{"error": "…"}` in plain English words; most also
have a stable `"code"` (like `"domain_invalid"`) and the values of the
message in `"params"` (like `{"domain": "…"}`), which programs can use
instead of the text. The web interface words them in the chosen language;
a code it does not know keeps the English text. The same goes for the
notes on DNS records (`note`, with `note_words`) and the details of health
checks (`detail`, with `detail_words`): each part of the text as a `code`
with its `params`, read one after the other.

| Area | Routes |
|---|---|
| Setup and session | `GET`/`POST /api/setup`, `GET`/`POST`/`DELETE /api/session`, `PUT /api/session/password`, `POST /api/session/two-factor`, `PUT /api/session/notices` (`{"on": false}` turns the mails about problems off; signed in with a password only), `PUT /api/session/language` (`{"language": "de"}`, `en` or `de`: the language of the mails to the admin; signed in with a password only) |
| Two-factor sign-in | `GET /api/session/two-factor`, `POST /api/session/two-factor/setup`, `POST …/enable`, `POST …/disable`, `POST …/backup-codes` (with `{"code"}`; signed in with a password only) |
| Administrators | `GET`/`POST /api/admins` (`{"email", "password", "all_domains", "domains"}`; without either, the whole server), `PUT /api/admins/{id}/access` (`{"all_domains": false, "domains": ["example.com"]}`), `DELETE /api/admins/{id}` |
| Settings | `GET`/`PUT /api/settings` (`mail_host`, `postmaster_address`, `server_ips`, `acme_email`, `mail_blocklists`, `mail_blocklists_default`, `mail_junk_score`, `mail_greylisting`, `mail_check_service` (`""` for the default), `reach_check_url` (`""` for none; `reach_check_off` says when `-reach-check=false`); values set by flag are locked) |
| Status | `GET /api/mail/status`, `GET /api/mail/traffic?range=24h\|7d` (hourly counts: `totals` and `series`), `GET /api/mail/health`, `GET /api/mail/readiness?host=`, `GET`/`POST /api/mail/reach` (the check from outside: its last result, and starting one, only signed in with a password), `POST /api/mail/checks/outbound`, `GET /api/activity` |
| Reverse proxy | `GET /api/mail/proxy-certificate?domain=<name>` (no sign-in): 200 when `<name>` is `autoconfig.` or `autodiscover.` of an active domain, else 404; Caddy's `on_demand_tls ask` (see [Docker.md](Docker.md#settings-for-mail-programs)) |
| Domains | `GET`/`POST /api/mail/domains`, `GET`/`DELETE /api/mail/domains/{domain}` (delete with `{"confirm": "<domain>"}`), `POST …/check`, `POST …/activate`, `GET …/records`, `PUT …/mta-sts` (`{"mode": "enforce"}`), `GET …/tls-reports`, `GET`/`POST …/deliverability`, `PUT …/organisation`, `PUT …/may-use-ai`, `PUT …/signature` (`{"add": true}`), `PUT …/plus-addressing` (`{"on": false}`), `PUT …/archive` (`{"years": 10, "hold": false}`), `GET …/archive?q=&after=&before=&cursor=`, `GET …/archive/messages/{id}`, `GET …/archive/export?q=&after=&before=`, `PUT …/client-host` (`{"name": "mail.example.com", "record": "cname"}` or `"address"`; `{"name": ""}` removes it) |
| Mailboxes | `GET`/`POST /api/mail/domains/{domain}/mailboxes`, `GET /api/mail/mailboxes`, `GET`/`PATCH`/`DELETE /api/mail/mailboxes/{id}`, `POST …/password`, `PUT …/kind`, `PUT …/keep-sent-copy`, `PUT …/booking`, `PUT …/grants`, `DELETE …/grants/{grantee}`, `GET`/`POST …/app-passwords`, `DELETE …/app-passwords/{app}`, `POST …/unblock`, `POST …/two-factor/off`, `GET …/rules`, `PUT …/out-of-office`, `PUT …/forwarding`, `PUT …/may-forward`, `PUT …/may-use-ai`, `GET …/apple-profile`, `GET /api/mail/mailbox-kinds` |
| Forwarding | `GET`/`POST /api/mail/domains/{domain}/aliases`, `GET /api/mail/aliases`, `GET`/`PUT`/`DELETE /api/mail/aliases/{id}` |
| Organisations | `GET`/`POST /api/mail/organisations`, `PATCH`/`DELETE /api/mail/organisations/{id}` |
| Import and export | below `/api/mail/domains/{domain}/mailboxes/{local_part}`: `POST /imports/check`, `POST`/`GET /imports`, `GET`/`DELETE /imports/{id}`, `POST /imports/{id}/start`, `POST /uploads`, `PUT /uploads/{id}?offset=N`, `GET /export` |

Passwords of other accounts given for an import go to the mail service
only and are never stored, logged, returned or written to the activity
log.

## Where mail is stored

In `<data>/mail`, next to OwnMail's own database `<data>/ownmail.db`, its
secret key and its certificates (see [Architecture.md](Architecture.md#data)).
Calendars and contacts are stored there too, next to the mail. Deleting a
mailbox or a domain deletes its stored mail, calendars and contacts. Back
up the whole data directory.

## Troubleshooting

- **The domain stays waiting for its mail records:** its MX record does not
  name the mail server yet, or the change has not reached its nameservers.
  The page shows what was found.
- **Mail to Gmail or Outlook lands in spam or is refused:** check Server
  status (reverse name, blocklists), that all records show as in place, and
  that outgoing port 25 is unblocked (or a relay is set up, with its
  servers in each domain's SPF record).
- **Mail programs cannot connect:** check that 993, 465 and 587 (and 4190
  for filters) are open in the firewall and that the certificate check in
  Server status is ok.
- **Logs:** OwnMail's log (`docker logs ownmail`, or `journalctl -u ownmail`
  with systemd). Logs never contain message contents or passwords.
