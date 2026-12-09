package filter

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"log/slog"
	"net"
	"net/netip"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/mailtest"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

func ip4(s string) []net.IPAddr { return []net.IPAddr{{IP: net.ParseIP(s)}} }

func TestBlocklists(t *testing.T) {
	st, err := storage.Open(t.TempDir(), storage.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var events []config.Event
	now := time.Now()
	f := New(Options{
		Store: st,
		Now:   func() time.Time { return now },
		Event: func(e config.Event) { events = append(events, e) },
		Resolver: &mailtest.Resolver{IP: map[string][]net.IPAddr{
			"1.2.0.192.zen.spamhaus.org": ip4("127.0.0.2"),       // SBL
			"4.2.0.192.zen.spamhaus.org": ip4("127.0.0.4"),       // XBL
			"2.2.0.192.zen.spamhaus.org": ip4("127.0.0.11"),      // PBL
			"2.2.0.192.bl.example":       ip4("127.0.0.2"),       // another list
			"3.2.0.192.zen.spamhaus.org": ip4("127.255.255.254"), // refused
			"3.2.0.192.bl.example":       ip4("127.255.255.254"),
		}},
	})
	zones := []string{"zen.spamhaus.org", "bl.example"}
	ctx := context.Background()
	for _, ip := range []string{"192.0.2.1", "192.0.2.4"} {
		if r := f.Blocklists(ctx, netip.MustParseAddr(ip), zones); r.Refuse != "zen.spamhaus.org" {
			t.Errorf("%s: %+v", ip, r)
		}
	}
	r := f.Blocklists(ctx, netip.MustParseAddr("192.0.2.2"), zones)
	if r.Refuse != "" || r.Score.Points != 2*PointsListed || r.Score.String() != "6 (listed:zen.spamhaus.org listed:bl.example)" {
		t.Errorf("PBL: %+v", r)
	}
	if r := f.Blocklists(ctx, netip.MustParseAddr("192.0.2.9"), zones); r.Refuse != "" || r.Score.Points != 0 {
		t.Errorf("clean: %+v", r)
	}
	// Refused queries: no listing, one event per zone and day.
	for i := 0; i < 3; i++ {
		if r := f.Blocklists(ctx, netip.MustParseAddr("192.0.2.3"), zones); r.Refuse != "" || r.Score.Points != 0 {
			t.Errorf("refused counted as listing: %+v", r)
		}
	}
	if len(events) != 2 || events[0].Kind != config.EventBlocklistRefused {
		t.Fatalf("events %+v", events)
	}
	now = now.Add(25 * time.Hour)
	f.Blocklists(ctx, netip.MustParseAddr("192.0.2.3"), zones[:1])
	if len(events) != 3 {
		t.Fatalf("no new event after a day: %d", len(events))
	}
}

// TestBlocklistsIPv6: IPv6 clients are looked up with the nibble-reversed
// name (RFC 5782 2.4), in every zone.
func TestBlocklistsIPv6(t *testing.T) {
	const listed = "1.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.8.b.d.0.1.0.0.2"
	const pbl = "2.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.8.b.d.0.1.0.0.2"
	if got := reverseName(netip.MustParseAddr("2001:db8::1")); got != listed {
		t.Fatalf("reverse name %s", got)
	}
	f := New(Options{Resolver: &mailtest.Resolver{IP: map[string][]net.IPAddr{
		listed + ".zen.spamhaus.org": ip4("127.0.0.3"), // CSS
		pbl + ".zen.spamhaus.org":    ip4("127.0.0.10"),
		pbl + ".bl.example":          ip4("127.0.0.2"),
	}}})
	zones := []string{"zen.spamhaus.org", "bl.example"}
	ctx := context.Background()
	if r := f.Blocklists(ctx, netip.MustParseAddr("2001:db8::1"), zones); r.Refuse != "zen.spamhaus.org" {
		t.Errorf("listed: %+v", r)
	}
	if r := f.Blocklists(ctx, netip.MustParseAddr("2001:db8::2"), zones); r.Refuse != "" || r.Score.String() != "6 (listed:zen.spamhaus.org listed:bl.example)" {
		t.Errorf("PBL: %+v", r)
	}
	if r := f.Blocklists(ctx, netip.MustParseAddr("2001:db8::9"), zones); r.Refuse != "" || r.Score.Points != 0 {
		t.Errorf("unlisted: %+v", r)
	}
	// An IPv4-mapped address is looked up as IPv4.
	f = New(Options{Resolver: &mailtest.Resolver{IP: map[string][]net.IPAddr{"1.2.0.192.zen.spamhaus.org": ip4("127.0.0.2")}}})
	if r := f.Blocklists(ctx, netip.MustParseAddr("::ffff:192.0.2.1"), zones); r.Refuse != "zen.spamhaus.org" {
		t.Errorf("mapped: %+v", r)
	}
}

// TestBlocklistsSecretZone: the access key in a Spamhaus DQS zone is used
// for the lookup only; the result, score, log and event show it masked.
func TestBlocklistsSecretZone(t *testing.T) {
	st, err := storage.Open(t.TempDir(), storage.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const key = "s3cr3tkey"
	const v6 = "1.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.8.b.d.0.1.0.0.2" // 2001:db8::1
	var events []config.Event
	var logs bytes.Buffer
	f := New(Options{
		Store:  st,
		Logger: slog.New(slog.NewTextHandler(&logs, nil)),
		Event:  func(e config.Event) { events = append(events, e) },
		Resolver: &mailtest.Resolver{IP: map[string][]net.IPAddr{
			"1.2.0.192." + key + ".zen.dq.spamhaus.net": ip4("127.0.0.2"),
			"2.2.0.192." + key + ".zen.dq.spamhaus.net": ip4("127.0.0.11"),
			"3.2.0.192." + key + ".zen.dq.spamhaus.net": ip4("127.255.255.254"),
			v6 + "." + key + ".zen.dq.spamhaus.net":     ip4("127.0.0.4"),
		}},
	})
	zones := []string{key + ".zen.dq.spamhaus.net"}
	ctx := context.Background()
	r := f.Blocklists(ctx, netip.MustParseAddr("192.0.2.1"), zones)
	if r.Refuse != "••••.zen.dq.spamhaus.net" {
		t.Errorf("refuse: %q", r.Refuse)
	}
	r = f.Blocklists(ctx, netip.MustParseAddr("192.0.2.2"), zones)
	if r.Score.String() != "3 (listed:••••.zen.dq.spamhaus.net)" {
		t.Errorf("score: %v", r.Score)
	}
	f.Blocklists(ctx, netip.MustParseAddr("192.0.2.3"), zones)
	// IPv6 through the DQS zone too.
	r = f.Blocklists(ctx, netip.MustParseAddr("2001:db8::1"), zones)
	if r.Refuse != "••••.zen.dq.spamhaus.net" {
		t.Errorf("IPv6 refuse: %q", r.Refuse)
	}
	if len(events) != 1 || strings.Contains(events[0].Detail, key) || !strings.Contains(events[0].Detail, "••••.zen.dq.spamhaus.net") {
		t.Errorf("event: %+v", events)
	}
	if strings.Contains(logs.String(), key) {
		t.Errorf("key in log: %s", logs.String())
	}
}

func TestCheckHeader(t *testing.T) {
	own := func(d string) bool { return d == "example.org" }
	h := func(lines ...string) textproto.MIMEHeader {
		r := textproto.NewReader(bufioReader(strings.Join(lines, "\r\n") + "\r\n\r\n"))
		m, err := r.ReadMIMEHeader()
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	ok := h("From: A <a@sender.test>", "Date: Mon, 23 Nov 2026 10:00:00 +0000", "Message-ID: <1@x>")
	if sc, d, _ := CheckHeader(ok, []string{"example.org"}, own); sc.Points != 0 || len(d) != 1 || d[0] != "sender.test" {
		t.Errorf("clean: %v %v", sc, d)
	}
	sc, _, _ := CheckHeader(h("From: a@sender.test"), nil, own)
	if sc.String() != "2 (no-message-id no-date)" {
		t.Errorf("missing: %v", sc)
	}
	sc, d, _ := CheckHeader(h("From: a@one.test", "From: b@two.test", "Date: x", "Message-ID: <1@x>"), nil, own)
	if sc.String() != "3.5 (bad-date multiple-from)" || len(d) != 2 {
		t.Errorf("multiple: %v %v", sc, d)
	}
	if sc, _, bad := CheckHeader(h("From: <<<", "Date: Mon, 23 Nov 2026 10:00:00 +0000", "Message-ID: <1@x>"), nil, own); sc.String() != "2.5 (bad-from)" || !bad {
		t.Errorf("malformed: %v %v", sc, bad)
	}
	// Values net/mail cannot read are reported, so port 25 can refuse them.
	for _, from := range []string{"alice@example.org <alice@example.org>", "Alice [CEO] <alice@example.org>", "<alice@example.org> (CEO"} {
		if _, d, bad := CheckHeader(h("From: "+from), nil, own); !bad || len(d) != 0 {
			t.Errorf("%q: unreadable %v, domains %v", from, bad, d)
		}
	}
	if _, _, bad := CheckHeader(h("Date: Mon, 23 Nov 2026 10:00:00 +0000"), nil, own); bad {
		t.Error("missing From reported as unreadable")
	}
	spoof := h(`From: "boss@example.org" <evil@attacker.test>`, "Date: Mon, 23 Nov 2026 10:00:00 +0000", "Message-ID: <1@x>")
	if sc, _, _ := CheckHeader(spoof, []string{"example.org"}, own); sc.String() != "3 (spoofed-name)" {
		t.Errorf("spoof: %v", sc)
	}
	// From our own domain the name is not suspicious.
	self := h(`From: "boss@example.org" <boss@example.org>`, "Date: Mon, 23 Nov 2026 10:00:00 +0000", "Message-ID: <1@x>")
	if sc, _, _ := CheckHeader(self, []string{"example.org"}, own); sc.Points != 0 {
		t.Errorf("self: %v", sc)
	}
}

func zipOf(t *testing.T, names ...string) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, n := range names {
		f, err := w.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte("x"))
	}
	w.Close()
	return b.Bytes()
}

// zipWith builds a zip archive of the given files (name, content).
func zipWith(t *testing.T, files ...[2]string) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, f := range files {
		fw, err := w.Create(f[0])
		if err != nil {
			t.Fatal(err)
		}
		fw.Write([]byte(f[1]))
	}
	w.Close()
	return b.Bytes()
}

// windowsProgram is the start of a Windows program: "MZ", the offset of the
// "PE" mark at 0x3c, and the mark.
func windowsProgram() []byte {
	b := make([]byte, 0x90)
	copy(b, "MZ")
	binary.LittleEndian.PutUint32(b[0x3c:], 0x80)
	copy(b[0x80:], "PE\x00\x00")
	return b
}

// oleFile is the start of an old Office file, with or without macros.
func oleFile(macros bool) []byte {
	b := append([]byte{}, oleMagic...)
	b = append(b, make([]byte, 504)...)
	name := "W\x00o\x00r\x00d\x00D\x00o\x00c\x00u\x00m\x00e\x00n\x00t\x00"
	if macros {
		name += string(vbaProject)
	}
	return append(b, name...)
}

func multipart(parts ...string) string {
	var b strings.Builder
	b.WriteString("From: a@sender.test\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=\"b1\"\r\n\r\n")
	b.WriteString("--b1\r\nContent-Type: text/plain\r\n\r\nSee attached.\r\n")
	for _, p := range parts {
		b.WriteString("--b1\r\n" + p + "\r\n")
	}
	b.WriteString("--b1--\r\n")
	return b.String()
}

func attachment(name, ctype string, body []byte) string {
	return "Content-Type: " + ctype + "\r\nContent-Disposition: attachment; filename=\"" + name + "\"\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
		base64.StdEncoding.EncodeToString(body)
}

func TestDangerousAttachment(t *testing.T) {
	nested := "Content-Type: message/rfc822\r\n\r\n" + strings.ReplaceAll(multipart(attachment("run.ps1", "text/plain", []byte("x"))), "b1", "b2")
	cases := []struct {
		name, msg, found string
		parsed           bool
	}{
		{"plain", "From: a@b.test\r\n\r\nHello.\r\n", "", true},
		{"pdf", multipart(attachment("invoice.pdf", "application/pdf", []byte("%PDF"))), "", true},
		{"exe", multipart(attachment("invoice.pdf.exe", "application/octet-stream", []byte("MZ"))), "invoice.pdf.exe", true},
		{"exe with trailing dot", multipart(attachment("setup.EXE.", "application/octet-stream", []byte("MZ"))), "setup.EXE.", true},
		{"docm", multipart(attachment("report.docm", "application/vnd.ms-word.document.macroEnabled.12", []byte("x"))), "report.docm", true},
		{"name in content type", multipart("Content-Type: application/octet-stream; name=\"x.vbs\"\r\n\r\nx"), "x.vbs", true},
		{"rfc 2231", multipart("Content-Type: application/octet-stream\r\nContent-Disposition: attachment; filename*=utf-8''r%C3%A9sum%C3%A9.js\r\n\r\nx"), "résumé.js", true},
		{"encoded word", multipart("Content-Type: application/octet-stream\r\nContent-Disposition: attachment; filename=\"=?utf-8?q?a.scr?=\"\r\n\r\nx"), "a.scr", true},
		{"zip with js", multipart(attachment("docs.zip", "application/zip", zipOf(t, "readme.txt", "dir/payload.js"))), "dir/payload.js", true},
		{"zip clean", multipart(attachment("docs.zip", "application/zip", zipOf(t, "readme.txt"))), "", true},
		{"nested message", multipart(nested), "run.ps1", true},
		{"windows program named pdf", multipart(attachment("invoice.pdf", "application/pdf", windowsProgram())), "invoice.pdf", true},
		{"program without a name", multipart("Content-Type: application/octet-stream\r\nContent-Transfer-Encoding: base64\r\n\r\n" + base64.StdEncoding.EncodeToString(windowsProgram())), "attachment", true},
		{"text starting with MZ", multipart(attachment("notes.txt", "text/plain", []byte("MZ is the start of a Windows program, but this is a note about it."))), "", true},
		{"linux program", multipart(attachment("photo.jpg", "image/jpeg", []byte("\x7fELF\x02\x01\x01"))), "photo.jpg", true},
		{"macos program", multipart(attachment("readme", "application/octet-stream", []byte("\xcf\xfa\xed\xfe\x07"))), "readme", true},
		{"old word file with macros", multipart(attachment("letter.doc", "application/msword", oleFile(true))), "letter.doc", true},
		{"old word file", multipart(attachment("letter.doc", "application/msword", oleFile(false))), "", true},
		{"document with macros", multipart(attachment("report.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", zipWith(t, [2]string{"word/document.xml", "<w/>"}, [2]string{"word/vbaProject.bin", "x"}))), "word/vbaProject.bin", true},
		{"document", multipart(attachment("report.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", zipWith(t, [2]string{"word/document.xml", "<w/>"}))), "", true},
		{"zip with a renamed program", multipart(attachment("photos.zip", "application/zip", zipWith(t, [2]string{"a.jpg", "jpeg"}, [2]string{"b.jpg", string(windowsProgram())}))), "b.jpg", true},
		{"zip named otherwise", multipart(attachment("data.bin", "application/octet-stream", zipWith(t, [2]string{"run.js", "x"}))), "run.js", true},
		{"broken boundary", "From: a@b.test\r\nContent-Type: multipart/mixed; boundary=\"b1\"\r\n\r\n--b1\r\nContent-Type: text/plain\r\n\r\nno end", "", false},
	}
	for _, c := range cases {
		found, parsed := DangerousAttachment(strings.NewReader(c.msg))
		if found != c.found || parsed != c.parsed {
			t.Errorf("%s: %q %v, want %q %v", c.name, found, parsed, c.found, c.parsed)
		}
	}
}

func TestNetwork(t *testing.T) {
	if Network(netip.MustParseAddr("192.0.2.77")) != "192.0.2.0/24" || Network(netip.MustParseAddr("2001:db8:1:2:3::9")) != "2001:db8:1:2::/64" {
		t.Fatal("network")
	}
}

func bufioReader(s string) *bufio.Reader { return bufio.NewReader(strings.NewReader(s)) }
