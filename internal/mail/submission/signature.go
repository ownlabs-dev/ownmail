package submission

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"html"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/textproto"
	"strings"
	"unicode/utf8"

	"github.com/ownlabs-dev/ownmail/internal/mail/msgtext"
)

// The signature the server adds (#163): mail programs that send over SMTP
// keep their own signature, so when the From domain asks for it, the
// mailbox's signature is added at the end of the text of a message to
// outside addresses. It goes at the very end, below any quoted text: the
// quote's boundary cannot be recognised reliably across mail programs.
//
// Only the parts that carry the text change, byte for byte everything else
// stays: in a multipart/alternative every text/plain and text/html part, in
// any other multipart (mixed, related) the first part. Signed or encrypted
// messages (multipart/signed, multipart/encrypted, S/MIME) are never
// touched, nor text in a charset other than UTF-8 or US-ASCII. A message
// whose text already holds the signature (the webmail and JMAP programs
// add it themselves) stays as it is.

// maxSignatureDepth bounds the nesting of multiparts looked into.
const maxSignatureDepth = 8

// addSignature returns msg (CRLF line ends) with sig added to its text, and
// whether it changed.
func addSignature(msg []byte, sig string) ([]byte, bool) {
	sig = strings.TrimSpace(strings.ReplaceAll(sig, "\r\n", "\n"))
	if sig == "" {
		return msg, false
	}
	a := &signer{sig: sig, want: normalizeSpace(sig)}
	out, changed := a.entity(msg, 0)
	if a.found || !changed {
		return msg, false
	}
	return out, true
}

type signer struct {
	sig  string
	want string // sig with its white space collapsed
	// found: some text already holds the signature; nothing changes then.
	found bool
}

// normalizeSpace collapses every run of white space into one space.
func normalizeSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

// splitEntity splits an entity into its header (with the CRLF of its last
// field) and its body.
func splitEntity(b []byte) (header, body []byte, ok bool) {
	if bytes.HasPrefix(b, []byte("\r\n")) {
		return nil, b[2:], true
	}
	i := bytes.Index(b, []byte("\r\n\r\n"))
	if i < 0 {
		return nil, nil, false
	}
	return b[:i+2], b[i+4:], true
}

func parseHeader(h []byte) (textproto.MIMEHeader, bool) {
	r := textproto.NewReader(bufio.NewReader(io.MultiReader(bytes.NewReader(h), strings.NewReader("\r\n"))))
	hdr, err := r.ReadMIMEHeader()
	return hdr, err == nil
}

// entity adds the signature to one entity (header and body).
func (a *signer) entity(b []byte, depth int) ([]byte, bool) {
	if depth > maxSignatureDepth {
		return b, false
	}
	rawHeader, body, ok := splitEntity(b)
	if !ok {
		return b, false
	}
	hdr, ok := parseHeader(rawHeader)
	if !ok {
		return b, false
	}
	mt, params, err := mime.ParseMediaType(hdr.Get("Content-Type"))
	if hdr.Get("Content-Type") == "" {
		mt, params, err = "text/plain", map[string]string{}, nil
	}
	if err != nil {
		return b, false
	}
	if disp, _, _ := mime.ParseMediaType(hdr.Get("Content-Disposition")); disp == "attachment" {
		return b, false
	}
	switch {
	case mt == "multipart/signed" || mt == "multipart/encrypted" ||
		mt == "application/pkcs7-mime" || mt == "application/x-pkcs7-mime":
		return b, false
	case strings.HasPrefix(mt, "multipart/"):
		nb, changed := a.multipart(body, params["boundary"], mt == "multipart/alternative", depth)
		if !changed {
			return b, false
		}
		return join(rawHeader, nb), true
	case mt == "text/plain" || mt == "text/html":
		return a.text(rawHeader, hdr, body, mt, params)
	}
	return b, false
}

func join(header, body []byte) []byte {
	out := make([]byte, 0, len(header)+2+len(body))
	out = append(out, header...)
	out = append(out, "\r\n"...)
	return append(out, body...)
}

// multipart adds the signature to the parts of a multipart body: to every
// part of an alternative, to the first of any other.
func (a *signer) multipart(body []byte, boundary string, alternative bool, depth int) ([]byte, bool) {
	if boundary == "" {
		return body, false
	}
	parts := partRanges(body, boundary)
	if len(parts) == 0 {
		return body, false
	}
	if !alternative {
		parts = parts[:1]
	}
	var out bytes.Buffer
	last, changed := 0, false
	for _, p := range parts {
		nb, c := a.entity(body[p[0]:p[1]], depth+1)
		if !c {
			continue
		}
		out.Write(body[last:p[0]])
		out.Write(nb)
		last, changed = p[1], true
	}
	if !changed {
		return body, false
	}
	out.Write(body[last:])
	return out.Bytes(), true
}

// partRanges finds the parts of a multipart body: [start, end) of each,
// without the line break before the next delimiter. Nil when the body is
// not closed by its final delimiter.
func partRanges(body []byte, boundary string) [][2]int {
	delim := []byte("--" + boundary)
	var parts [][2]int
	start := -1
	for i := 0; i < len(body); {
		end := bytes.Index(body[i:], []byte("\r\n"))
		lineEnd := len(body)
		if end >= 0 {
			lineEnd = i + end
		}
		line := body[i:lineEnd]
		if bytes.HasPrefix(line, delim) {
			rest := line[len(delim):]
			closing := bytes.HasPrefix(rest, []byte("--"))
			if closing {
				rest = rest[2:]
			}
			if len(bytes.TrimRight(rest, " \t")) == 0 {
				if start >= 0 {
					// A delimiter right after another: an empty part.
					parts = append(parts, [2]int{start, max(start, i-2)})
				}
				if closing {
					return parts
				}
				start = lineEnd + 2
			}
		}
		if end < 0 {
			break
		}
		i = lineEnd + 2
	}
	return nil
}

// text adds the signature to a text/plain or text/html part.
func (a *signer) text(rawHeader []byte, hdr textproto.MIMEHeader, body []byte, mt string, params map[string]string) ([]byte, bool) {
	charset := strings.ToLower(params["charset"])
	if charset != "" && charset != "utf-8" && charset != "us-ascii" {
		return join(rawHeader, body), false
	}
	cte := strings.ToLower(strings.TrimSpace(hdr.Get("Content-Transfer-Encoding")))
	text, ok := decodeBody(body, cte)
	if !ok || !utf8.Valid(text) {
		return join(rawHeader, body), false
	}
	var added string
	if mt == "text/plain" {
		if strings.Contains(normalizeSpace(string(text)), a.want) {
			a.found = true
			return join(rawHeader, body), false
		}
		added = string(text)
		if added != "" && !strings.HasSuffix(added, "\n") {
			added += "\r\n"
		}
		added += "\r\n-- \r\n" + strings.ReplaceAll(a.sig, "\n", "\r\n") + "\r\n"
	} else {
		if strings.Contains(normalizeSpace(msgtext.HTMLText(string(text))), a.want) {
			a.found = true
			return join(rawHeader, body), false
		}
		added = insertHTML(string(text), `<div class="ownmail-signature">-- <br>`+strings.ReplaceAll(html.EscapeString(a.sig), "\n", "<br>")+"</div>")
	}

	ascii := isASCII(added)
	newCTE := cte
	switch cte {
	case "quoted-printable", "base64":
	case "8bit", "binary":
	default:
		if !ascii {
			newCTE = "quoted-printable"
		}
	}
	header := rawHeader
	if newCTE != cte {
		header = replaceField(header, "Content-Transfer-Encoding", newCTE)
	}
	if !ascii && charset != "utf-8" {
		p := map[string]string{}
		for k, v := range params {
			p[k] = v
		}
		p["charset"] = "utf-8"
		header = replaceField(header, "Content-Type", mime.FormatMediaType(mt, p))
	}
	return join(header, encodeBody(added, newCTE)), true
}

// insertHTML puts sig before the end of the document's body, or at its end.
func insertHTML(doc, sig string) string {
	lower := strings.ToLower(doc)
	for _, end := range []string{"</body>", "</html>"} {
		if i := strings.LastIndex(lower, end); i >= 0 {
			return doc[:i] + sig + doc[i:]
		}
	}
	return doc + sig
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func decodeBody(body []byte, cte string) ([]byte, bool) {
	switch cte {
	case "quoted-printable":
		b, err := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(body)))
		return b, err == nil
	case "base64":
		clean := bytes.Map(func(r rune) rune {
			if r == '\r' || r == '\n' || r == ' ' || r == '\t' {
				return -1
			}
			return r
		}, body)
		b, err := base64.StdEncoding.DecodeString(string(clean))
		return b, err == nil
	case "", "7bit", "8bit", "binary":
		return body, true
	}
	return nil, false
}

func encodeBody(text, cte string) []byte {
	var b bytes.Buffer
	switch cte {
	case "quoted-printable":
		w := quotedprintable.NewWriter(&b)
		io.WriteString(w, text)
		w.Close()
		if !bytes.HasSuffix(b.Bytes(), []byte("\r\n")) {
			b.WriteString("\r\n")
		}
	case "base64":
		enc := base64.StdEncoding.EncodeToString([]byte(text))
		for len(enc) > 76 {
			b.WriteString(enc[:76] + "\r\n")
			enc = enc[76:]
		}
		b.WriteString(enc + "\r\n")
	default:
		b.WriteString(text)
	}
	return b.Bytes()
}

// replaceField removes every field named name (with its continuation
// lines) from a raw header and adds it with value at the end.
func replaceField(header []byte, name, value string) []byte {
	var out bytes.Buffer
	skip := false
	for _, line := range bytes.SplitAfter(header, []byte("\r\n")) {
		if len(line) == 0 {
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			if !skip {
				out.Write(line)
			}
			continue
		}
		colon := bytes.IndexByte(line, ':')
		skip = colon > 0 && strings.EqualFold(strings.TrimSpace(string(line[:colon])), name)
		if !skip {
			out.Write(line)
		}
	}
	out.WriteString(name + ": " + value + "\r\n")
	return out.Bytes()
}
