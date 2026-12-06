package jmap

import (
	"bufio"
	"bytes"
	"io"
	"mime"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	gomessage "github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"
	"github.com/emersion/go-message/textproto"

	"github.com/ownlabs-dev/ownmail/internal/mail/client"
	"github.com/ownlabs-dev/ownmail/internal/mail/msgtext"
)

// Parsing messages into JMAP's view (RFC 8621, 4.1). Messages are
// untrusted: the depth, the number of parts, the bytes read and the values
// kept are bounded; broken parts are skipped.

const (
	maxParts       = msgtext.MaxParts
	maxDepth       = msgtext.MaxDepth
	maxScanBytes   = 64 << 20
	previewRunes   = 256
	maxHeaderValue = 64 << 10
	maxHTMLPreview = 256 << 10
)

// bodyPart is an EmailBodyPart.
type bodyPart struct {
	PartID      string
	Size        int64
	Header      textproto.Header
	Name        string
	Type        string
	Charset     string
	Disposition string
	Cid         string
	Language    []string
	Location    string
	SubParts    []*bodyPart

	// value is the part's text (decoded), kept for parts asked for.
	value     []byte
	truncated bool
	encProb   bool
}

func (p *bodyPart) multipart() bool { return strings.HasPrefix(p.Type, "multipart/") }

// parseOpts say what a parse looks for.
type parseOpts struct {
	// body walks the parts; without it only the header is read.
	body bool
	// values: keep the text of text parts, at most valueLimit bytes each
	// (0: no text).
	valueLimit int
	// capture is the part id whose decoded content is written to out.
	capture string
	out     io.Writer
	outMax  int64
}

// parsedMsg is a parsed message.
type parsedMsg struct {
	header     textproto.Header
	headerOK   bool
	root       *bodyPart
	textBody   []*bodyPart
	htmlBody   []*bodyPart
	atts       []*bodyPart
	captured   bool
	captureBig bool
	// bytes read from the message
	read int64
}

type counter struct {
	r io.Reader
	n int64
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// parseMessage reads a message from r.
func parseMessage(r io.Reader, o parseOpts) *parsedMsg {
	cr := &counter{r: io.LimitReader(r, maxScanBytes)}
	pm := &parsedMsg{}
	br := bufio.NewReader(cr)
	h, err := textproto.ReadHeader(br)
	if err != nil && h.Len() == 0 {
		pm.read = cr.n
		return pm
	}
	pm.header, pm.headerOK = h, true
	if !o.body {
		pm.read = cr.n
		return pm
	}
	w := &partWalker{o: o, pm: pm, left: max(o.valueLimit, maxHTMLPreview)}
	e, err := gomessage.New(gomessage.Header{Header: h}, br)
	var root *bodyPart
	if e != nil {
		root = w.part(e, err != nil, "", 0)
	}
	if root != nil && !root.multipart() && root.PartID == "" {
		root.PartID = "1"
	}
	pm.root = root
	if root != nil {
		text, html, atts := []*bodyPart{}, []*bodyPart{}, []*bodyPart{}
		if root.multipart() {
			parseStructure(root.SubParts, strings.TrimPrefix(root.Type, "multipart/"), root.Type == "multipart/alternative", &text, &html, &atts)
		} else {
			parseStructure([]*bodyPart{root}, "mixed", false, &text, &html, &atts)
		}
		pm.textBody, pm.htmlBody, pm.atts = text, html, atts
	}
	pm.read = cr.n
	return pm
}

type partWalker struct {
	o     parseOpts
	pm    *parsedMsg
	parts int
	// left is how much text of the message may still be kept.
	left int
}

// part reads one part (and those inside it); e's body is decoded already.
func (w *partWalker) part(e *gomessage.Entity, encProblem bool, id string, depth int) *bodyPart {
	w.parts++
	h := e.Header.Header
	p := &bodyPart{PartID: id, Header: h}
	ct, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil || ct == "" {
		ct, params = "text/plain", map[string]string{}
	}
	p.Type = strings.ToLower(ct)
	if cs := params["charset"]; cs != "" {
		p.Charset = strings.ToLower(cs)
	} else if strings.HasPrefix(p.Type, "text/") {
		p.Charset = "us-ascii"
	}
	disp, dparams, _ := mime.ParseMediaType(h.Get("Content-Disposition"))
	p.Disposition = strings.ToLower(disp)
	p.Name = decodeWord(dparams["filename"])
	if p.Name == "" {
		p.Name = decodeWord(params["name"])
	}
	p.Cid = strings.Trim(strings.TrimSpace(h.Get("Content-Id")), "<>")
	if l := h.Get("Content-Language"); l != "" {
		for _, x := range strings.Split(l, ",") {
			if x = strings.TrimSpace(x); x != "" {
				p.Language = append(p.Language, x)
			}
		}
	}
	p.Location = strings.TrimSpace(h.Get("Content-Location"))
	if p.multipart() && depth < maxDepth {
		p.PartID = ""
		mr := e.MultipartReader()
		if mr == nil {
			return p
		}
		n := 0
		for w.parts < maxParts {
			sub, err := mr.NextPart()
			if sub == nil {
				break
			}
			n++
			sid := strconv.Itoa(n)
			if id != "" {
				sid = id + "." + sid
			}
			if sp := w.part(sub, err != nil, sid, depth+1); sp != nil {
				p.SubParts = append(p.SubParts, sp)
			}
		}
		return p
	}
	if p.PartID == "" {
		p.PartID = "1"
	}
	// A leaf: count its size, keep its text, capture it.
	keep := 0
	isText := p.Type == "text/plain" || p.Type == "text/html"
	if isText && w.o.valueLimit > 0 {
		keep = w.o.valueLimit
		if p.Type == "text/html" {
			keep = max(keep, maxHTMLPreview)
		}
		keep = min(keep, w.left)
	}
	var dst io.Writer = io.Discard
	var buf bytes.Buffer
	capture := w.o.capture != "" && w.o.capture == p.PartID && w.o.out != nil
	if keep > 0 || capture {
		dst = &buf
	}
	limit := int64(keep)
	if capture {
		limit = w.o.outMax + 1
	}
	n, _ := io.Copy(dst, io.LimitReader(e.Body, limit))
	rest, _ := io.Copy(io.Discard, e.Body)
	p.Size = n + rest
	if capture {
		if p.Size > w.o.outMax {
			w.pm.captureBig = true
		} else {
			w.o.out.Write(buf.Bytes())
			w.pm.captured = true
		}
	}
	if keep > 0 {
		v := buf.Bytes()
		if len(v) > keep {
			v = v[:keep]
		}
		if rest > 0 {
			p.truncated = true
		}
		if !utf8.Valid(v) {
			if p.truncated {
				// cut inside a character
				for len(v) > 0 && !utf8.Valid(v) {
					v = v[:len(v)-1]
				}
			}
			if !utf8.Valid(v) {
				v = bytes.ToValidUTF8(v, []byte("�"))
				encProblem = true
			}
		}
		p.value = v
		p.encProb = encProblem
		w.left -= len(v)
	}
	return p
}

func decodeWord(s string) string {
	if s == "" {
		return ""
	}
	dec := new(mime.WordDecoder)
	if d, err := dec.DecodeHeader(s); err == nil {
		s = d
	}
	return strings.ToValidUTF8(s, "�")
}

func isInlineMedia(t string) bool {
	return strings.HasPrefix(t, "image/") || strings.HasPrefix(t, "audio/") || strings.HasPrefix(t, "video/")
}

// parseStructure sorts the parts into text body, HTML body and
// attachments, as RFC 8621, 4.1.4 describes.
func parseStructure(parts []*bodyPart, multipartType string, inAlternative bool, textBody, htmlBody, atts *[]*bodyPart) {
	text, html := textBody, htmlBody
	textLength, htmlLength := -1, -1
	if text != nil {
		textLength = len(*text)
	}
	if html != nil {
		htmlLength = len(*html)
	}
	for i, p := range parts {
		isInline := p.Disposition != "attachment" &&
			(p.Type == "text/plain" || p.Type == "text/html" || isInlineMedia(p.Type)) &&
			(i == 0 || (multipartType != "related" && (isInlineMedia(p.Type) || p.Name == "")))
		switch {
		case p.multipart():
			sub := strings.TrimPrefix(p.Type, "multipart/")
			parseStructure(p.SubParts, sub, inAlternative || sub == "alternative", text, html, atts)
		case isInline:
			if multipartType == "alternative" {
				switch p.Type {
				case "text/plain":
					if text != nil {
						*text = append(*text, p)
					}
				case "text/html":
					if html != nil {
						*html = append(*html, p)
					}
				default:
					*atts = append(*atts, p)
				}
				continue
			} else if inAlternative {
				if p.Type == "text/plain" {
					html = nil
				}
				if p.Type == "text/html" {
					text = nil
				}
			}
			if text != nil {
				*text = append(*text, p)
			}
			if html != nil {
				*html = append(*html, p)
			}
			if (text == nil || html == nil) && isInlineMedia(p.Type) {
				*atts = append(*atts, p)
			}
		default:
			*atts = append(*atts, p)
		}
	}
	if multipartType == "alternative" && text != nil && html != nil {
		if textLength == len(*text) && htmlLength != len(*html) {
			*text = append(*text, (*html)[htmlLength:]...)
		}
		if htmlLength == len(*html) && textLength != len(*text) {
			*html = append(*html, (*text)[textLength:]...)
		}
	}
}

// preview is the start of the message's text.
func (pm *parsedMsg) preview() string {
	var b strings.Builder
	for _, p := range pm.textBody {
		if len(p.value) == 0 {
			continue
		}
		s := string(p.value)
		if p.Type == "text/html" {
			s = client.HTMLText(s)
		}
		b.WriteString(s)
		b.WriteByte(' ')
		if b.Len() > previewRunes*4 {
			break
		}
	}
	s := strings.Join(strings.Fields(b.String()), " ")
	if utf8.RuneCountInString(s) > previewRunes {
		s = string([]rune(s)[:previewRunes])
	}
	return s
}

// hasAttachment: a part that is not shown within the text.
func (pm *parsedMsg) hasAttachment() bool {
	for _, a := range pm.atts {
		if a.Disposition == "attachment" || a.Cid == "" {
			return true
		}
	}
	return false
}

// findPart returns the part with an id.
func (p *bodyPart) find(id string) *bodyPart {
	if p == nil {
		return nil
	}
	if p.PartID == id {
		return p
	}
	for _, s := range p.SubParts {
		if f := s.find(id); f != nil {
			return f
		}
	}
	return nil
}

// ---- header values ----

func mailHeader(h textproto.Header) mail.Header {
	return mail.Header{Header: gomessage.Header{Header: h}}
}

// rawValues returns the raw values of a field (after the colon, unfolding
// kept), in order.
func rawValues(h textproto.Header, key string) []string {
	var out []string
	fs := h.FieldsByKey(key)
	for fs.Next() {
		raw, err := fs.Raw()
		if err != nil {
			out = append(out, " "+fs.Value())
			continue
		}
		s := string(raw)
		if i := strings.IndexByte(s, ':'); i >= 0 {
			s = s[i+1:]
		}
		s = strings.TrimSuffix(strings.TrimSuffix(s, "\n"), "\r")
		if len(s) > maxHeaderValue {
			s = s[:maxHeaderValue]
		}
		out = append(out, strings.ToValidUTF8(s, "�"))
	}
	return out
}

// allHeaders is the "headers" property: every field in order.
func allHeaders(h textproto.Header) []map[string]string {
	out := []map[string]string{}
	fs := h.Fields()
	for fs.Next() {
		raw, err := fs.Raw()
		v := " " + fs.Value()
		if err == nil {
			s := string(raw)
			if i := strings.IndexByte(s, ':'); i >= 0 {
				s = s[i+1:]
			}
			v = strings.TrimSuffix(strings.TrimSuffix(s, "\n"), "\r")
		}
		if len(v) > maxHeaderValue {
			v = v[:maxHeaderValue]
		}
		out = append(out, map[string]string{"name": strings.ToValidUTF8(fs.Key(), "?"), "value": strings.ToValidUTF8(v, "�")})
		if len(out) >= 1000 {
			break
		}
	}
	return out
}

func asText(raw string) string {
	s := strings.Join(strings.Fields(raw), " ")
	return decodeWord(s)
}

type emailAddress struct {
	Name  *string `json:"name"`
	Email string  `json:"email"`
}

func asAddresses(raw string) []emailAddress {
	out := []emailAddress{}
	h := mail.Header{}
	h.Set("X", strings.TrimSpace(raw))
	list, err := h.AddressList("X")
	if err != nil {
		return out
	}
	for _, a := range list {
		e := emailAddress{Email: strings.ToValidUTF8(a.Address, "")}
		if a.Name != "" {
			n := strings.ToValidUTF8(a.Name, "�")
			e.Name = &n
		}
		out = append(out, e)
		if len(out) >= 1000 {
			break
		}
	}
	return out
}

func asMessageIDs(raw string) []string {
	h := mail.Header{}
	h.Set("X", raw)
	ids, err := h.MsgIDList("X")
	if err != nil || len(ids) == 0 {
		return nil
	}
	if len(ids) > 100 {
		ids = ids[len(ids)-100:]
	}
	for i := range ids {
		ids[i] = strings.ToValidUTF8(ids[i], "")
	}
	return ids
}

func asDate(raw string) *string {
	h := mail.Header{}
	h.Set("Date", strings.TrimSpace(raw))
	t, err := h.Date()
	if err != nil || t.IsZero() {
		return nil
	}
	s := t.Format(time.RFC3339)
	return &s
}

func asURLs(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		p = strings.TrimSpace(p)
		if strings.HasPrefix(p, "<") {
			if i := strings.IndexByte(p, '>'); i > 0 {
				if u, err := url.Parse(p[1:i]); err == nil {
					out = append(out, u.String())
				}
			}
		}
	}
	if out == nil {
		return nil
	}
	return out
}

// headerValue is a header:<name>[:as<form>][:all] property's value.
func headerValue(h textproto.Header, name, form string, all bool) any {
	raws := rawValues(h, name)
	conv := func(raw string) any {
		switch form {
		case "Raw":
			return raw
		case "Text":
			return asText(raw)
		case "Addresses":
			return asAddresses(raw)
		case "GroupedAddresses":
			return []map[string]any{{"name": nil, "addresses": asAddresses(raw)}}
		case "MessageIds":
			if ids := asMessageIDs(raw); ids != nil {
				return ids
			}
			return nil
		case "Date":
			if d := asDate(raw); d != nil {
				return *d
			}
			return nil
		case "URLs":
			if u := asURLs(raw); u != nil {
				return u
			}
			return nil
		}
		return raw
	}
	if all {
		out := make([]any, len(raws))
		for i, r := range raws {
			out[i] = conv(r)
		}
		return out
	}
	if len(raws) == 0 {
		return nil
	}
	return conv(raws[len(raws)-1])
}

// headerProp parses "header:<name>[:as<form>][:all]"; ok false when the
// property is not one, err text when it is invalid.
func headerProp(p string) (name, form string, all bool, ok bool, bad bool) {
	rest, isHeader := strings.CutPrefix(p, "header:")
	if !isHeader {
		return "", "", false, false, false
	}
	parts := strings.Split(rest, ":")
	name = parts[0]
	if name == "" || len(parts) > 3 {
		return "", "", false, true, true
	}
	form = "Raw"
	for _, x := range parts[1:] {
		switch {
		case x == "all":
			all = true
		case strings.HasPrefix(x, "as"):
			form = strings.TrimPrefix(x, "as")
			switch form {
			case "Raw", "Text", "Addresses", "GroupedAddresses", "MessageIds", "Date", "URLs":
			default:
				return "", "", false, true, true
			}
		default:
			return "", "", false, true, true
		}
	}
	return name, form, all, true, false
}

func gomessageRead(r io.Reader) (*gomessage.Entity, error) { return gomessage.Read(r) }
