package filter

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash"
	"io"
	"path"
	"regexp"
	"strings"

	"github.com/emersion/go-message"
)

// The attachment rules (docs/Architecture.md, "Attachments"). They run on
// mail from outside (port 25) and on mail our mailboxes send (the
// submission pipeline), and decide by what an attachment is called and by
// what it is: programs, scripts, shortcuts, disk images, Office files with
// macros, and these inside archives, also archives in archives. Clearly
// harmful attachments refuse the message; suspicious ones only add points,
// which count for mail from outside. The scan also takes the checksums of
// the attachments, for the lists of known malware (malware.go).

// dangerous are file name extensions of attachments that are refused:
// programs, scripts, installers, shortcuts, disk images, help files and
// Office files with macros. It follows what big mail services refuse.
var dangerous = map[string]bool{}

func init() {
	for _, ext := range strings.Fields(`
		exe scr com bat cmd pif cpl dll sys drv ocx vxd ex_ lib
		js jse mjs vbs vbe vb wsf wsh wsc sct ps1 psm1 psd1 ps1xml psc1 hta msh msh1 msh2 mshxml
		msi msp mst msix msixbundle appx appxbundle appinstaller application xbap jar jnlp apk
		lnk url scf inf ins isp reg msc gadget shb nsh library-ms settingcontent-ms appref-ms
		chm hlp diagcab diagcfg diagpkg cab
		iso img vhd vhdx dmg
		ade adp mde accde
		docm dotm xlsm xltm xlam xll pptm potm ppam ppsm sldm`) {
		dangerous[ext] = true
	}
}

// archiveExt are file name extensions of archives. An encrypted archive
// holding one of them hides what it holds twice; such mail is refused.
var archiveExt = map[string]bool{
	"zip": true, "rar": true, "7z": true, "gz": true, "tgz": true, "bz2": true, "tbz": true,
	"tbz2": true, "xz": true, "txz": true, "tar": true, "ace": true, "arj": true, "lzh": true,
	"z": true, "zipx": true, "cab": true, "iso": true, "img": true,
}

// extension is the lowercase extension of name, without the dot.
func extension(name string) string {
	name = strings.ToLower(strings.TrimRight(name, " .\t"))
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[i+1:]
	}
	return ""
}

// DangerousName tells whether a file name has a refused extension.
func DangerousName(name string) bool { return dangerous[extension(name)] }

// Points of suspicious attachments (mail from outside only).
const (
	PointsEncryptedArchive = 2.5 // an archive with a password: its content cannot be checked
	PointsLoginPage        = 3.0 // an HTML attachment that asks for a password or sends a form elsewhere
	PointsPDFScript        = 1.5 // a PDF with JavaScript
	PointsRTFObject        = 2.5 // an RTF document with embedded objects
	PointsRemoteTemplate   = 3.0 // an Office document that loads a template or object from the internet
	PointsSuspiciousFile   = 3.0 // a malware list calls the attachment suspicious
)

// Limits of the attachment scan. Everything that is not looked at because
// of them is let through: the rules refuse what they recognise, they do not
// refuse what they cannot read.
const (
	maxDepth = 5   // MIME nesting
	maxParts = 500 // MIME parts
	// maxScanBytes: attachments, and files in archives, up to this size are
	// looked at in full; of bigger ones only the start.
	maxScanBytes = 10 << 20
	// maxArchiveFiles: files per archive that are looked at.
	maxArchiveFiles = 1000
	// maxArchiveDepth: archives in an attached archive that are looked
	// into.
	maxArchiveDepth = 3
	// maxUnpackBytes: bytes unpacked from all archives of one message, so
	// a small archive that unpacks to a lot cannot keep the server busy.
	maxUnpackBytes = 50 << 20
	// peekBytes: the start of a file that is read when the rest is not.
	peekBytes = 64 << 10
	// maxFiles: checksums kept per message for the malware lists.
	maxFiles = 20
	// maxRelsBytes: the size up to which an Office document's list of
	// links (a .rels file) is read.
	maxRelsBytes = 256 << 10
)

// File is an attachment (or a file inside an archive) by its checksums.
type File struct {
	Name   string
	SHA1   [sha1.Size]byte
	SHA256 [sha256.Size]byte
}

// Attachments is what ScanAttachments found in a message.
type Attachments struct {
	// Refused names the first attachment that refuses the message (the
	// attachment's own name, or the file's inside an archive); "" when
	// none does.
	Refused string
	// Parsed is false when the MIME structure could not be read
	// completely; that alone is no reason to refuse the message.
	Parsed bool
	// Score holds the points of suspicious attachments.
	Score Score
	// Files are the attachments and files in archives that were read in
	// full, for KnownMalware; at most maxFiles.
	Files []File
}

// DangerousAttachment returns the name of the first attachment ScanAttachments
// refuses, and whether the structure was read completely.
func DangerousAttachment(r io.Reader) (name string, parsed bool) {
	a := ScanAttachments(r)
	return a.Refused, a.Parsed
}

// ScanAttachments looks through the MIME structure of the message in r.
func ScanAttachments(r io.Reader) Attachments {
	e, err := message.Read(r)
	if e == nil || (err != nil && !message.IsUnknownCharset(err) && !message.IsUnknownEncoding(err)) {
		return Attachments{}
	}
	s := &scan{out: Attachments{Parsed: true}, reasons: map[string]bool{}}
	s.walk(e, 0)
	return s.out
}

type scan struct {
	out      Attachments
	parts    int
	unpacked int64
	reasons  map[string]bool // points are added once per reason
}

func (s *scan) refuse(name string) {
	if s.out.Refused == "" {
		s.out.Refused = name
	}
}

func (s *scan) done() bool { return s.out.Refused != "" }

func (s *scan) points(p float64, reason string) {
	if !s.reasons[reason] {
		s.reasons[reason] = true
		s.out.Score.Add(p, reason)
	}
}

func (s *scan) walk(e *message.Entity, depth int) {
	if s.done() {
		return
	}
	s.parts++
	if s.parts > maxParts || depth > maxDepth {
		s.out.Parsed = false
		return
	}
	names := fileNames(e.Header)
	for _, n := range names {
		if DangerousName(n) {
			s.refuse(n)
			return
		}
	}
	mt, _, _ := e.Header.ContentType()
	switch {
	case strings.HasPrefix(mt, "multipart/"):
		mr := e.MultipartReader()
		if mr == nil {
			s.out.Parsed = false
			return
		}
		for {
			p, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				return
			}
			if p == nil || (err != nil && !message.IsUnknownCharset(err) && !message.IsUnknownEncoding(err)) {
				s.out.Parsed = false
				return
			}
			s.walk(p, depth+1)
			if s.done() {
				return
			}
		}
	case mt == "message/rfc822":
		inner, err := message.Read(e.Body)
		if inner == nil || (err != nil && !message.IsUnknownCharset(err) && !message.IsUnknownEncoding(err)) {
			s.out.Parsed = false
			return
		}
		s.walk(inner, depth+1)
	case strings.HasPrefix(mt, "text/") && len(names) == 0:
		// The message's own text, not an attachment.
	default:
		name := "attachment"
		if len(names) > 0 {
			name = names[0]
		}
		s.attachment(e.Body, name, mt)
	}
}

// attachment reads one attachment: its checksums over all of it, its
// content up to maxScanBytes.
func (s *scan) attachment(body io.Reader, name, mt string) {
	h1, h256 := sha1.New(), sha256.New()
	var buf bytes.Buffer
	n, err := io.Copy(&buf, io.TeeReader(io.LimitReader(body, maxScanBytes+1), io.MultiWriter(h1, h256)))
	if err != nil {
		return
	}
	complete := n <= maxScanBytes
	if !complete {
		// Too big to look into; the checksum is still taken over all of it.
		if _, err := io.Copy(io.MultiWriter(h1, h256), body); err != nil {
			return
		}
	}
	// Pictures are not looked up in the malware lists: they would take
	// most of the lookups and are hardly ever listed. SVG pictures are
	// documents that can run scripts, so they are.
	if n > 0 && (!strings.HasPrefix(mt, "image/") || mt == "image/svg+xml" || extension(name) == "svg") {
		s.addFile(name, h1, h256)
	}
	b := buf.Bytes()
	if !complete {
		b = b[:peekBytes]
	}
	s.content(name, b, complete, 0)
}

func (s *scan) addFile(name string, h1, h256 hash.Hash) {
	if len(s.out.Files) >= maxFiles {
		return
	}
	f := File{Name: name}
	h1.Sum(f.SHA1[:0])
	h256.Sum(f.SHA256[:0])
	s.out.Files = append(s.out.Files, f)
}

// content looks at what a file is, whatever its name says. b is the whole
// file when complete, otherwise its start; depth counts the archives it is
// in.
func (s *scan) content(name string, b []byte, complete bool, depth int) {
	switch {
	case isProgram(b), hasMacros(b), isDiskImage(b), isShortcut(b), isHelpFile(b):
		s.refuse(name)
	case !complete:
		// Archives and documents are only looked into in full.
	case bytes.HasPrefix(b, []byte("PK\x03\x04")):
		s.zip(b, depth)
	case bytes.HasPrefix(b, []byte("\x1f\x8b")):
		if zr, err := gzip.NewReader(bytes.NewReader(b)); err == nil {
			inner := strings.TrimSuffix(strings.TrimSuffix(path.Base(name), ".gz"), ".GZ")
			if zr.Name != "" {
				inner = zr.Name
			}
			if strings.HasSuffix(strings.ToLower(name), ".tgz") {
				inner = strings.TrimSuffix(inner, path.Ext(inner)) + ".tar"
			}
			s.inArchive(inner, zr, depth)
		}
	case bytes.HasPrefix(b, []byte("BZh")):
		inner := strings.TrimSuffix(path.Base(name), path.Ext(name))
		s.inArchive(inner, bzip2.NewReader(bytes.NewReader(b)), depth)
	case isTar(b):
		s.tar(b, depth)
	case bytes.HasPrefix(b, []byte("%PDF-")):
		s.pdf(name, b)
	case bytes.HasPrefix(b, []byte("{\\rtf")):
		if bytes.Contains(b, []byte("\\objdata")) {
			s.points(PointsRTFObject, "attachment-rtf-object")
		}
	case isSVG(name, b):
		s.svg(name, b)
	case isHTML(name, b):
		s.html(name, b)
	}
}

// unpack reads one file out of an archive, within the limits: all of it up
// to maxScanBytes, otherwise its start.
func (s *scan) unpack(r io.Reader) (b []byte, complete bool) {
	left := int64(maxUnpackBytes) - s.unpacked
	if left <= 0 {
		return nil, false
	}
	limit := min(int64(maxScanBytes), left)
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	s.unpacked += int64(len(b))
	if err != nil && len(b) == 0 {
		return nil, false
	}
	complete = err == nil && int64(len(b)) <= limit
	if !complete {
		if len(b) > peekBytes {
			b = b[:peekBytes]
		}
		return b, false
	}
	return b, true
}

// inArchive checks one file found in an archive (also the one file of a
// gzip or bzip2 stream): its name, then its content.
func (s *scan) inArchive(inner string, r io.Reader, depth int) {
	if DangerousName(inner) || strings.EqualFold(path.Base(inner), "vbaProject.bin") {
		s.refuse(inner)
		return
	}
	b, complete := s.unpack(r)
	if len(b) == 0 {
		return
	}
	if complete {
		h1, h256 := sha1.New(), sha256.New()
		h1.Write(b)
		h256.Write(b)
		s.addFile(inner, h1, h256)
	}
	if depth+1 > maxArchiveDepth {
		// Deeper archives are not opened, but a program is still one.
		if isProgram(b) || hasMacros(b) || isDiskImage(b) || isShortcut(b) || isHelpFile(b) {
			s.refuse(inner)
		}
		return
	}
	s.content(inner, b, complete, depth+1)
}

// zip looks into a zip archive (also an Office document): the names of its
// files, their content, and archives in it. Files with a password cannot
// be read: one that is an archive refuses the message, others add points.
func (s *scan) zip(b []byte, depth int) {
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return
	}
	for i, f := range zr.File {
		if i >= maxArchiveFiles || s.done() {
			return
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if f.Flags&0x1 != 0 {
			switch {
			case DangerousName(f.Name):
				s.refuse(f.Name)
			case archiveExt[extension(f.Name)]:
				s.refuse(f.Name)
			default:
				s.points(PointsEncryptedArchive, "attachment-encrypted")
			}
			continue
		}
		if strings.HasSuffix(strings.ToLower(f.Name), ".rels") {
			if !DangerousName(f.Name) {
				s.rels(f)
			}
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		s.inArchive(f.Name, rc, depth)
		rc.Close()
	}
}

// isTar tells whether b is a tar archive (POSIX or GNU).
func isTar(b []byte) bool {
	return len(b) >= 512 && (bytes.Equal(b[257:262], []byte("ustar")))
}

func (s *scan) tar(b []byte, depth int) {
	tr := tar.NewReader(bytes.NewReader(b))
	for i := 0; i < maxArchiveFiles && !s.done(); i++ {
		h, err := tr.Next()
		if err != nil {
			return
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		s.inArchive(h.Name, tr, depth)
	}
}

// relsRe finds the relationships of an Office document's link list.
var relsRe = regexp.MustCompile(`(?is)<Relationship\b[^>]*>`)

var (
	relsTarget   = regexp.MustCompile(`(?i)\bTarget\s*=\s*"([^"]*)"`)
	relsType     = regexp.MustCompile(`(?i)\bType\s*=\s*"([^"]*)"`)
	relsExternal = regexp.MustCompile(`(?i)\bTargetMode\s*=\s*"External"`)
)

// rels checks the links of an Office document. A template or an embedded
// object loaded from the internet is a known way in for malware (template
// injection) and adds points; one through the mhtml: or ms-…: schemes of
// Windows (as in CVE-2022-30190) refuses the message.
func (s *scan) rels(f *zip.File) {
	if f.UncompressedSize64 > maxRelsBytes {
		return
	}
	rc, err := f.Open()
	if err != nil {
		return
	}
	b, _ := io.ReadAll(io.LimitReader(rc, maxRelsBytes))
	rc.Close()
	s.unpacked += int64(len(b))
	for _, rel := range relsRe.FindAll(b, -1) {
		if !relsExternal.Match(rel) {
			continue
		}
		t := relsTarget.FindSubmatch(rel)
		if t == nil {
			continue
		}
		target := strings.ToLower(strings.TrimSpace(string(t[1])))
		if strings.HasPrefix(target, "mhtml:") || strings.HasPrefix(target, "ms-") || strings.Contains(target, "!x-usc:") {
			s.refuse(f.Name)
			return
		}
		ty := relsType.FindSubmatch(rel)
		if ty == nil || !(strings.HasPrefix(target, "http:") || strings.HasPrefix(target, "https:") || strings.HasPrefix(target, `\\`) || strings.HasPrefix(target, "file:")) {
			continue
		}
		switch path.Base(strings.ToLower(string(ty[1]))) {
		case "attachedtemplate", "oleobject", "frame", "subdocument":
			s.points(PointsRemoteTemplate, "attachment-remote-template")
		}
	}
}

// pdfLaunch and pdfScript are the names in a PDF that start a program or
// run JavaScript (as written, or with a character in #xx form).
var (
	pdfLaunch = regexp.MustCompile(`/(?:L|#4[cC])(?:a|#61)(?:u|#75)(?:n|#6[eE])(?:c|#63)(?:h|#68)\b`)
	pdfScript = regexp.MustCompile(`/(?:J|#4[aA])(?:S|#53)\b|/(?:J|#4[aA])(?:a|#61)(?:v|#76)(?:a|#61)(?:S|#53)(?:c|#63)(?:r|#72)(?:i|#69)(?:p|#70)(?:t|#74)\b`)
)

// pdf refuses a PDF that starts a program when opened (/Launch) and adds
// points for one with JavaScript. Names inside compressed parts of the
// file are not seen.
func (s *scan) pdf(name string, b []byte) {
	if pdfLaunch.Match(b) {
		s.refuse(name)
		return
	}
	if pdfScript.Match(b) {
		s.points(PointsPDFScript, "attachment-pdf-script")
	}
}

// isSVG and isHTML tell an SVG picture or an HTML page by name or by how
// it starts.
func isSVG(name string, b []byte) bool {
	if extension(name) == "svg" || extension(name) == "svgz" {
		return true
	}
	head := lowerHead(b, 1024)
	return bytes.Contains(head, []byte("<svg")) && !bytes.Contains(head, []byte("<html"))
}

func isHTML(name string, b []byte) bool {
	switch extension(name) {
	case "htm", "html", "xhtml", "shtml", "mht", "mhtml":
		return true
	}
	head := bytes.TrimLeft(lowerHead(b, 1024), "\xef\xbb\xbf \t\r\n")
	for _, p := range []string{"<!doctype html", "<html", "<head", "<script", "<body", "<meta", "<iframe", "<form"} {
		if bytes.HasPrefix(head, []byte(p)) {
			return true
		}
	}
	return false
}

func lowerHead(b []byte, n int) []byte {
	if len(b) > n {
		b = b[:n]
	}
	return bytes.ToLower(b)
}

var (
	svgActive = regexp.MustCompile(`(?i)<script\b|\son[a-z]+\s*=|javascript:|<foreignobject\b|<iframe\b|<embed\b`)
	// HTML smuggling: a page that builds a file in the browser and saves it.
	htmlBuild = regexp.MustCompile(`(?i)\batob\s*\(|new\s+blob\b|new\s+uint8array\b|fromcharcode\b|data:application/[a-z0-9.+-]+;base64,`)
	htmlSave  = regexp.MustCompile(`(?i)mssaveoropenblob|mssaveblob|createobjecturl|\.download\s*=|<a\b[^>]*\bdownload\b|setattribute\s*\(\s*["']download`)
	// A login page: a password field, or a form that sends to the internet.
	htmlLogin = regexp.MustCompile(`(?i)<input\b[^>]*type\s*=\s*["']?password|<form\b[^>]*action\s*=\s*["']?https?:`)
)

// svg refuses an SVG picture that runs scripts or holds web content: such
// pictures are used to show fake sign-in pages and to fetch malware.
func (s *scan) svg(name string, b []byte) {
	if bytes.HasPrefix(b, []byte("\x1f\x8b")) {
		return
	}
	if svgActive.Match(b) {
		s.refuse(name)
	}
}

// html refuses an HTML attachment that builds a file in the browser and
// saves it (HTML smuggling), and adds points for one that asks for a
// password or sends a form to the internet (a fake sign-in page).
func (s *scan) html(name string, b []byte) {
	if htmlBuild.Match(b) && htmlSave.Match(b) {
		s.refuse(name)
		return
	}
	if htmlLogin.Match(b) {
		s.points(PointsLoginPage, "attachment-login-page")
	}
}

// isProgram tells whether b starts like a program for Windows, Linux or
// macOS. A Windows program is only taken as one when its header leads to
// the "PE" mark, so a text that happens to start with "MZ" is not.
func isProgram(b []byte) bool {
	if len(b) >= 0x40 && b[0] == 'M' && b[1] == 'Z' {
		off := int(binary.LittleEndian.Uint32(b[0x3c:]))
		return off >= 0x40 && off+4 <= len(b) && string(b[off:off+4]) == "PE\x00\x00"
	}
	if len(b) < 4 {
		return false
	}
	switch string(b[:4]) {
	case "\x7fELF", // Linux
		"\xfe\xed\xfa\xce", "\xfe\xed\xfa\xcf", "\xce\xfa\xed\xfe", "\xcf\xfa\xed\xfe", // macOS
		"\xca\xfe\xba\xbe": // macOS, several architectures (also a Java class)
		return true
	}
	return false
}

// oleMagic starts the files of old Office versions (.doc, .xls, .ppt).
var oleMagic = []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1")

// vbaProject is the name of the part that holds macros in such a file, as
// it is written there (UTF-16).
var vbaProject = []byte("_\x00V\x00B\x00A\x00_\x00P\x00R\x00O\x00J\x00E\x00C\x00T\x00")

// hasMacros tells whether b is an old Office file with macros.
func hasMacros(b []byte) bool {
	return bytes.HasPrefix(b, oleMagic) && bytes.Contains(b, vbaProject)
}

// isDiskImage tells whether b is a CD/DVD image (ISO 9660 or UDF) or a
// virtual disk (VHD, VHDX): Windows opens them with a double click and
// shows the files inside without the warnings for downloaded files.
func isDiskImage(b []byte) bool {
	if len(b) >= 0x8006 {
		switch string(b[0x8001:0x8006]) {
		case "CD001", "BEA01":
			return true
		}
	}
	return bytes.HasPrefix(b, []byte("vhdxfile")) || bytes.HasPrefix(b, []byte("conectix"))
}

// lnkMagic starts a Windows shortcut: the header size and the class id.
var lnkMagic = []byte("\x4c\x00\x00\x00\x01\x14\x02\x00\x00\x00\x00\x00\xc0\x00\x00\x00\x00\x00\x00\x46")

func isShortcut(b []byte) bool { return bytes.HasPrefix(b, lnkMagic) }

// isHelpFile tells a compiled Windows help file (.chm), which can run
// scripts.
func isHelpFile(b []byte) bool { return bytes.HasPrefix(b, []byte("ITSF\x03\x00\x00\x00")) }

// nameParam finds a (file)name parameter in a header value that
// mime.ParseMediaType refused; mail clients are lenient, so this is too.
var nameParam = regexp.MustCompile(`(?i)\bname\*?(?:\*\d+)?\*?\s*=\s*"?([^";\r\n]+)`)

// fileNames returns the file names an entity declares (Content-Disposition
// filename, Content-Type name), decoded.
func fileNames(h message.Header) []string {
	var out []string
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		if d, err := wordDecoder.DecodeHeader(v); err == nil {
			v = d
		}
		out = append(out, v)
	}
	if _, p, err := h.ContentDisposition(); err == nil {
		add(p["filename"])
	} else {
		for _, m := range nameParam.FindAllStringSubmatch(h.Get("Content-Disposition"), -1) {
			add(m[1])
		}
	}
	if _, p, err := h.ContentType(); err == nil {
		add(p["name"])
	} else {
		for _, m := range nameParam.FindAllStringSubmatch(h.Get("Content-Type"), -1) {
			add(m[1])
		}
	}
	return out
}
