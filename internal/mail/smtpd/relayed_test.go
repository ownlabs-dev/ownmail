package smtpd

import (
	"bufio"
	"context"
	"crypto/tls"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-smtp"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

func TestParseReceived(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		v, ip, helo string
	}{
		{"from helo.example (rdns.example [203.0.113.5])\r\n\tby relay.example (Postfix) with ESMTPS id 4F; Mon, 7 Dec 2026 10:00:00 +0100", "203.0.113.5", "helo.example"},
		{"from helo.example (unknown [IPv6:2001:db8::5]) by relay.example (Postfix) with ESMTP id 4F", "2001:db8::5", "helo.example"},
		{"from rdns.example ([203.0.113.5]:4711 helo=helo.example) by relay.example with esmtps (Exim 4.97) id 1t", "203.0.113.5", "helo.example"},
		{"from [203.0.113.5] (helo=helo.example) by relay.example with esmtp (Exim 4.97)", "203.0.113.5", "helo.example"},
		{"from unknown (HELO helo.example) (203.0.113.5) by relay.example with SMTP; 7 Dec 2026", "203.0.113.5", "helo.example"},
		{"from host.outbound.example (2603:10a6::5) by relay.example (2603:10a6::9) with Microsoft SMTP Server", "2603:10a6::5", "host.outbound.example"},
		{"from mail-sor-f41.google.com (mail-sor-f41.google.com. [209.85.220.41]) by mx.google.com with SMTPS id x", "209.85.220.41", "mail-sor-f41.google.com"},
		{"from helo.example ([203.0.113.5])\r\n\tby mail.example.net (OwnMail) with ESMTPS (TLS1.3) id 0011;", "203.0.113.5", "helo.example"},
		// An address literal as HELO: the address in the comment is the client.
		{"from [198.51.100.1] (unknown [203.0.113.5]) by relay.example (Postfix)", "203.0.113.5", "[198.51.100.1]"},
		{"from unknown (unknown [::ffff:203.0.113.5]) by relay.example", "203.0.113.5", ""},
	} {
		ip, helo, ok := parseReceived(c.v)
		if !ok || ip.String() != c.ip || helo != c.helo {
			t.Errorf("%q: %v %q %v, want %s %q", c.v, ip, helo, ok, c.ip, c.helo)
		}
	}
	for _, v := range []string{
		"by relay.example (Postfix, from userid 0) id 4F; Mon, 7 Dec 2026",
		"from helo.example by relay.example with ESMTP",
		"from helo.example (rdns.example) by relay.example (1.2.3.4)",
		"",
	} {
		if ip, _, ok := parseReceived(v); ok {
			t.Errorf("%q: read %v", v, ip)
		}
	}
}

func TestRelayedClient(t *testing.T) {
	t.Parallel()
	trusted := func(a netip.Addr) bool { return netip.MustParsePrefix("203.0.113.0/24").Contains(a) }
	hdr := func(lines ...string) []field {
		fields, _, _, err := readHeader(strings.NewReader(strings.Join(lines, "\r\n") + "\r\n\r\nbody"))
		if err != nil {
			t.Fatal(err)
		}
		return fields
	}
	// The relay's own field, then a forged one: only the first counts.
	ip, helo, ok := relayedClient(hdr(
		"Received: from bad.example (bad.example [198.51.100.7]) by relay.example (Postfix)",
		"Received: from mx.sender.test (mx.sender.test [192.0.2.10]) by mx.sender.test",
		"Subject: hi"), trusted)
	if !ok || ip.String() != "198.51.100.7" || helo != "bad.example" {
		t.Fatalf("%v %q %v", ip, helo, ok)
	}
	// The relay's own hops (its content filter, a second relay) are passed over.
	ip, _, ok = relayedClient(hdr(
		"Received: from localhost (localhost [127.0.0.1]) by relay.example (Postfix)",
		"Received: from relay2.example (relay2.example [203.0.113.20]) by relay.example (Postfix)",
		"Received: from mx.sender.test (mx.sender.test [192.0.2.10]) by relay2.example (Postfix)",
		"Received: from forged.example ([198.51.100.99]) by mx.sender.test"), trusted)
	if !ok || ip.String() != "192.0.2.10" {
		t.Fatalf("hops: %v %v", ip, ok)
	}
	// A field that cannot be read stops the search; a later one is never read.
	if ip, _, ok = relayedClient(hdr(
		"Received: by relay.example (Postfix, from userid 0)",
		"Received: from mx.sender.test ([192.0.2.10]) by relay.example"), trusted); ok {
		t.Fatalf("unreadable field passed over: %v", ip)
	}
	if _, _, ok = relayedClient(hdr("Subject: no trace"), trusted); ok {
		t.Fatal("no Received field")
	}
}

// relayConfig trusts 203.0.113.0/24 as an incoming relay.
func relayConfig(t *testing.T) *config.Config {
	cfg := bigConfig(t)
	cfg.IncomingRelays = []config.IncomingRelay{{Name: "Backup MX", Networks: []string{"203.0.113.0/24"}}}
	return cfg
}

// viaRelay prepends the Received field a relay adds for a client.
func viaRelay(client, helo, msg string) string {
	return "Received: from " + helo + " (" + helo + " [" + client + "])\r\n\tby relay.example (Postfix) with ESMTPS id 4F;\r\n\tMon, 7 Dec 2026 10:00:00 +0100\r\n" + msg
}

func headOf(m string) string { return m[:strings.Index(m, "\r\n\r\n")] }

func TestRelayJudgesTheClient(t *testing.T) {
	t.Parallel()
	e := start(t, relayConfig(t))
	senderDNS(t, e, "")
	e.from("203.0.113.9")
	c := dial(t, e.addr, false)
	// The client is in the sender's SPF and has a reverse name: a clean pass,
	// though the relay itself is neither.
	if err := send(c, "a@sender.test", []string{"alice@example.org"}, viaRelay("192.0.2.10", "mx.sender.test", goodMsg)); err != nil {
		t.Fatal(err)
	}
	msgs := inbox(t, e, idAlice)
	if len(msgs) != 1 {
		t.Fatalf("%d messages", len(msgs))
	}
	h := headOf(msgs[0])
	if !strings.Contains(h, "spf=pass smtp.mailfrom=sender.test") || !strings.Contains(h, "X-Ownmail-Score: 0\r\n") {
		t.Fatalf("not judged by the client:\n%s", h)
	}
	// Our own trace names the relay that connected.
	if !strings.Contains(h, "\r\nReceived: from sender.test ([203.0.113.9])\r\n") {
		t.Fatalf("trace:\n%s", h)
	}

	// A forged field below the relay's own is ignored: the relay received the
	// message from 198.51.100.7, which SPF does not allow.
	forged := viaRelay("198.51.100.7", "bad.example", viaRelay("192.0.2.10", "mx.sender.test", goodMsg))
	if err := send(c, "a@sender.test", []string{"alice@example.org"}, forged); err != nil {
		t.Fatal(err)
	}
	msgs = inbox(t, e, idAlice)
	if len(msgs) != 2 || !strings.Contains(headOf(msgs[1]), "spf=fail") || !strings.Contains(headOf(msgs[1]), "no-ptr spf-fail") {
		t.Fatalf("forged field believed:\n%s", headOf(msgs[len(msgs)-1]))
	}

	// Without a readable field, the relay's own address is judged (and
	// nothing is refused).
	noTrace := "Received: by relay.example (Postfix, from userid 0)\r\n" + goodMsg
	if err := send(c, "a@sender.test", []string{"alice@example.org"}, noTrace); err != nil {
		t.Fatal(err)
	}
	if msgs = inbox(t, e, idAlice); len(msgs) != 3 || !strings.Contains(headOf(msgs[2]), "spf=fail") {
		t.Fatalf("fallback: %d", len(msgs))
	}
}

func TestRelayNeverRefusesAfterData(t *testing.T) {
	t.Parallel()
	e := start(t, relayConfig(t))
	senderDNS(t, e, "v=DMARC1; p=reject")
	// The client is listed (Spamhaus SBL refuses directly connected servers).
	e.res.IP["7.100.51.198.zen.spamhaus.org"] = []net.IPAddr{{IP: net.ParseIP("127.0.0.3")}}
	e.from("203.0.113.9")
	c := dial(t, e.addr, false)

	// Unknown recipients are still refused at RCPT: a relay that checks
	// recipients first never accepts them.
	if err := c.Mail("a@sender.test", nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Rcpt("nobody@example.org", nil); code(err) != 550 {
		t.Fatalf("unknown recipient: %v", err)
	}
	c.Reset()

	// Listed client, SPF fail, DMARC p=reject: each alone would be refused
	// from a direct connection. Through the relay it goes to Junk.
	if err := send(c, "a@sender.test", []string{"alice@example.org"}, viaRelay("198.51.100.7", "bad.example", goodMsg)); err != nil {
		t.Fatalf("refused after the relay accepted it: %v", err)
	}
	junk := folder(t, e, idAlice, "Junk")
	if len(junk) != 1 || len(inbox(t, e, idAlice)) != 0 {
		t.Fatalf("not in Junk: %d", len(junk))
	}
	if h := headOf(junk[0]); !strings.Contains(h, "relay-refused") || !strings.Contains(h, "dmarc=fail") || !strings.Contains(h, "no-ptr spf-fail") {
		t.Fatalf("header:\n%s", h)
	}

	// A dangerous attachment is not refused either, nor delivered: it is
	// held in the quarantine, listed as held in the record of filtered
	// mail, and can be released into Junk with a warning.
	exe := viaRelay("192.0.2.10", "mx.sender.test", strings.Replace(withAttachment("invoice.exe", "application/octet-stream", "TVo="),
		"MIME-Version", "Subject: Your invoice\r\nMIME-Version", 1))
	if err := send(c, "a@sender.test", []string{"alice@example.org"}, exe); err != nil {
		t.Fatalf("attachment refused: %v", err)
	}
	if len(folder(t, e, idAlice, "Junk")) != 1 || len(inbox(t, e, idAlice)) != 0 {
		t.Fatal("dangerous attachment delivered")
	}
	ctx := context.Background()
	filtered, err := e.store.SearchFiltered(ctx, storage.FilteredQuery{Domain: "example.org"})
	if err != nil {
		t.Fatal(err)
	}
	var held []storage.Filtered
	for _, f := range filtered.Entries {
		if f.Outcome == storage.FilteredRefused {
			t.Fatalf("recorded as refused: %+v", f)
		}
		if f.Outcome == storage.FilteredHeld {
			held = append(held, f)
		}
	}
	if len(held) != 1 || !held[0].Releasable || held[0].Subject != "Your invoice" || !strings.Contains(held[0].Reasons, "invoice.exe") {
		t.Fatalf("filtered %+v", filtered)
	}
	if _, err := e.store.ReleaseQuarantined(ctx, "example.org", held[0].ID, func(string) string { return "[Dangerous attachment]" }); err != nil {
		t.Fatal(err)
	}
	junk = folder(t, e, idAlice, "Junk")
	if len(junk) != 2 || !strings.Contains(headOf(junk[1]), "\r\nSubject: [Dangerous attachment] Your invoice") ||
		!strings.Contains(headOf(junk[1]), "(OwnMail) with ESMTP") || len(inbox(t, e, idAlice)) != 0 {
		t.Fatalf("released: %d\n%s", len(junk), headOf(junk[len(junk)-1]))
	}

	// The same message from the client directly is refused at RCPT.
	e.from("198.51.100.7")
	d := dial(t, e.addr, false)
	if err := send(d, "a@sender.test", []string{"alice@example.org"}, goodMsg); code(err) != 554 {
		t.Fatalf("direct: %v", err)
	}
}

func TestRelayNotLimitedPerClient(t *testing.T) {
	t.Parallel()
	e := start(t, relayConfig(t)) // 3 connections per client
	e.from("203.0.113.9")
	for i := 0; i < 5; i++ {
		c, err := net.Dial("tcp", e.addr)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.SetReadDeadline(time.Now().Add(5 * time.Second))
		line, _ := bufio.NewReader(c).ReadString('\n')
		if !strings.HasPrefix(line, "220 ") {
			t.Fatalf("connection %d: %q", i+1, line)
		}
	}
}

func TestRelayPort(t *testing.T) {
	t.Parallel()
	e := start(t, relayConfig(t), func(o *Options) { o.RelayOnly = true })
	greeting := func() string {
		c, err := net.Dial("tcp", e.addr)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.SetReadDeadline(time.Now().Add(5 * time.Second))
		line, _ := bufio.NewReader(c).ReadString('\n')
		return line
	}
	// Anyone else is refused before any SMTP.
	e.from("198.51.100.7")
	if g := greeting(); !strings.HasPrefix(g, "554 5.7.1 ") {
		t.Fatalf("untrusted: %q", g)
	}
	// The relay must use STARTTLS.
	e.from("203.0.113.9")
	c := dial(t, e.addr, false)
	if err := c.Mail("a@sender.test", nil); code(err) != 530 {
		t.Fatalf("without TLS: %v", err)
	}
	c, err := smtp.DialStartTLS(e.addr, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := send(c, "a@sender.test", []string{"alice@example.org"}, viaRelay("192.0.2.10", "mx.sender.test", goodMsg)); err != nil {
		t.Fatal(err)
	}
	if len(inbox(t, e, idAlice)) != 1 {
		t.Fatal("not delivered")
	}
}

// Some refusals stay refusals through a relay: junk that no mailbox here
// would keep (#175; turning it into Junk would accept it and lose it, so
// a bounce to a possibly forged sender is the lesser evil) and a message
// that has gone round too often.
func TestRelayRefusalsThatStay(t *testing.T) {
	t.Parallel()
	noDate := strings.Replace(goodMsg, "Date: Mon, 23 Nov 2026 10:00:00 +0000\r\n", "", 1)
	hops := strings.Repeat("Received: from a.test by b.test; Mon, 23 Nov 2026 10:00:00 +0000\r\n", maxReceived) + goodMsg
	for _, tc := range []struct {
		name     string
		to       string
		msg      string
		code     int
		enhanced smtp.EnhancedCode
	}{
		// No PTR, SPF fail, no Date: 5 points.
		{"junk to a forward only", "out@example.org", viaRelay("198.51.100.7", "bad.example", noDate), 550, smtp.EnhancedCode{5, 7, 1}},
		// Listed client: refused directly, Junk through the relay, and so
		// kept nowhere.
		{"refused to a forward only", "out@example.org", viaRelay("198.51.100.8", "bad.example", goodMsg), 550, smtp.EnhancedCode{5, 7, 1}},
		{"too many hops", "alice@example.org", viaRelay("192.0.2.10", "mx.sender.test", hops), 554, smtp.EnhancedCode{5, 4, 6}},
		{"junk to a mailbox", "alice@example.org", viaRelay("198.51.100.7", "bad.example", noDate), 0, smtp.EnhancedCode{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// A config of its own: starting validates (and normalizes) it.
			cfg := fwdConfig(t)
			cfg.IncomingRelays = []config.IncomingRelay{{Name: "Backup MX", Networks: []string{"203.0.113.0/24"}}}
			e := start(t, cfg)
			senderDNS(t, e, "")
			e.res.IP["8.100.51.198.zen.spamhaus.org"] = []net.IPAddr{{IP: net.ParseIP("127.0.0.3")}}
			e.from("203.0.113.9")
			c := dial(t, e.addr, false)
			err := send(c, "a@sender.test", []string{tc.to}, tc.msg)
			if got := code(err); got != tc.code {
				t.Fatalf("answer %d: %v", got, err)
			}
			if tc.code != 0 && enhanced(err) != tc.enhanced {
				t.Fatalf("enhanced code: %v", err)
			}
			e.q.Flush()
			if got := e.sink.Messages(); len(got) != 0 {
				t.Fatalf("forwarded: %+v", got)
			}
			if n := len(folder(t, e, idAlice, "Junk")) + len(inbox(t, e, idAlice)); (n == 1) != (tc.code == 0) {
				t.Fatalf("kept: %d", n)
			}
		})
	}
}

// The score judges the HELO name the relay reports for its client, never
// the relay's own.
func TestRelayScoresTheClientsHelo(t *testing.T) {
	t.Parallel()
	e := start(t, relayConfig(t))
	senderDNS(t, e, "")
	e.from("203.0.113.9")
	c, err := smtp.Dial(e.addr)
	if err == nil {
		err = c.Hello("desktop-pc") // would be helo-bad
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	for i, tc := range []struct{ msg, want string }{
		{viaRelay("192.0.2.10", "mx.sender.test", goodMsg), "X-Ownmail-Score: 0\r\n"},
		{viaRelay("192.0.2.10", "example.org", goodMsg), "X-Ownmail-Score: 2 (helo-ours)\r\n"},
		{viaRelay("192.0.2.10", "desktop-pc", goodMsg), "X-Ownmail-Score: 1 (helo-bad)\r\n"},
		// No HELO name in the relay's field: none is scored.
		{"Received: from unknown ([192.0.2.10]) by relay.example (Postfix)\r\n" + goodMsg, "X-Ownmail-Score: 0\r\n"},
	} {
		if err := send(c, "a@sender.test", []string{"alice@example.org"}, tc.msg); err != nil {
			t.Fatal(err)
		}
		if m := inbox(t, e, idAlice); len(m) != i+1 || !strings.Contains(m[i], tc.want) {
			t.Fatalf("%d: %q", i, m[len(m)-1])
		}
	}
}

// Mail from a relay is never accepted to be kept nowhere: a dangerous
// attachment no mailbox would hold is refused as from a direct connection,
// a full quarantine is a temporary answer, and a group's refusal of its
// sender stands.
func TestRelayNeverKeptNowhere(t *testing.T) {
	t.Parallel()
	exe := viaRelay("192.0.2.10", "mx.sender.test", withAttachment("invoice.exe", "application/octet-stream", "TVo="))
	setup := func(t *testing.T) (*env, *smtp.Client) {
		cfg := relayConfig(t)
		cfg.Aliases = append(cfg.Aliases,
			config.Alias{Address: "club@example.org", Targets: []string{"alice@example.org", "friend@partner.test"}, SenderPolicy: config.SenderMembers})
		e := start(t, cfg)
		senderDNS(t, e, "")
		e.res.TXT["partner.test"] = []string{"v=spf1 ip4:198.51.100.0/24 -all"}
		e.from("203.0.113.9")
		return e, dial(t, e.addr, false)
	}
	held := func(t *testing.T, e *env) int {
		page, err := e.store.SearchFiltered(context.Background(), storage.FilteredQuery{Domain: "example.org"})
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, f := range page.Entries {
			if f.Outcome == storage.FilteredHeld {
				n++
			}
		}
		return n
	}

	t.Run("dangerous to a forward only", func(t *testing.T) {
		t.Parallel()
		e, c := setup(t)
		err := send(c, "a@sender.test", []string{"out@example.org"}, exe)
		if code(err) != 554 || enhanced(err) != (smtp.EnhancedCode{5, 7, 1}) || !strings.Contains(err.Error(), "invoice.exe") {
			t.Fatalf("answer: %v", err)
		}
		e.q.Flush()
		if got := e.sink.Messages(); len(got) != 0 || held(t, e) != 0 {
			t.Fatalf("kept: forwarded %d, held %d", len(got), held(t, e))
		}
	})

	t.Run("quarantine full", func(t *testing.T) {
		t.Parallel()
		e, c := setup(t)
		fill := make([]storage.Filtered, 1000)
		for i := range fill {
			fill[i] = storage.Filtered{Domain: "example.org", StorageID: idAlice, Recipient: "alice@example.org", Sender: "x@sender.test"}
		}
		if err := e.store.Quarantine(context.Background(), strings.NewReader("Subject: x\r\n\r\nx\r\n"), fill); err != nil {
			t.Fatal(err)
		}
		err := send(c, "a@sender.test", []string{"alice@example.org"}, exe)
		if code(err) != 452 || enhanced(err) != (smtp.EnhancedCode{4, 3, 1}) {
			t.Fatalf("answer: %v", err)
		}
		if n := len(inbox(t, e, idAlice)) + len(folder(t, e, idAlice, "Junk")); n != 0 {
			t.Fatalf("stored: %d", n)
		}
	})

	t.Run("group refuses the sender", func(t *testing.T) {
		t.Parallel()
		e, c := setup(t)
		// A member outside, but the relayed client is not in partner.test's SPF.
		msg := viaRelay("192.0.2.10", "mx.sender.test", "From: friend@partner.test\r\nTo: club@example.org\r\nSubject: hi\r\nDate: Mon, 23 Nov 2026 10:00:00 +0000\r\nMessage-ID: <1@partner.test>\r\n\r\nHello.\r\n")
		err := send(c, "friend@partner.test", []string{"club@example.org"}, msg)
		if code(err) != 550 || err.Error() != errGroupDenied.Error() {
			t.Fatalf("answer: %v", err)
		}
		e.q.Flush()
		if n := len(inbox(t, e, idAlice)) + len(folder(t, e, idAlice, "Junk")) + len(e.sink.Messages()); n != 0 {
			t.Fatalf("delivered: %d", n)
		}
		// From a client the SPF allows, it goes through.
		ok := strings.Replace(msg, "192.0.2.10", "198.51.100.9", 1)
		if err := send(c, "friend@partner.test", []string{"club@example.org"}, ok); err != nil {
			t.Fatalf("allowed client: %v", err)
		}
	})
}
