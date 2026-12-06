package jmap

import (
	"encoding/json"
	"io"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ownlabs-dev/ownmail/internal/mail/msgtext"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// Keywords and IMAP flags. \Deleted (marked for removal in IMAP) has no
// keyword: it is kept as it is.
var flagKeyword = map[string]string{
	storage.FlagSeen:     "$seen",
	storage.FlagFlagged:  "$flagged",
	storage.FlagAnswered: "$answered",
	storage.FlagDraft:    "$draft",
}

func keywordsOf(flags []string) map[string]bool {
	out := map[string]bool{}
	for _, f := range flags {
		if k, ok := flagKeyword[f]; ok {
			out[k] = true
		} else if !strings.HasPrefix(f, `\`) {
			out[strings.ToLower(f)] = true
		}
	}
	return out
}

// flagsOf turns keywords into flags, keeping \Deleted from old.
func flagsOf(kw map[string]bool, old []string) []string {
	var out []string
	if slices.Contains(old, storage.FlagDeleted) {
		out = append(out, storage.FlagDeleted)
	}
	for k, on := range kw {
		if !on {
			continue
		}
		found := false
		for f, kk := range flagKeyword {
			if strings.EqualFold(k, kk) {
				out = append(out, f)
				found = true
			}
		}
		if !found {
			out = append(out, k)
		}
	}
	return out
}

func hasKeyword(it storage.MailItem, kw string) bool {
	return keywordsOf(it.Flags)[strings.ToLower(kw)]
}

func blobOf(rowID string) string { return "m" + rowID }

func partBlob(rowID, partID string) string {
	return "m" + rowID + "_" + strings.ReplaceAll(partID, ".", "-")
}

// defaults of Email/get.
var (
	defaultEmailProps = []string{"id", "blobId", "threadId", "mailboxIds", "keywords", "size", "receivedAt",
		"messageId", "inReplyTo", "references", "sender", "from", "to", "cc", "bcc", "replyTo", "subject",
		"sentAt", "hasAttachment", "preview", "bodyValues", "textBody", "htmlBody", "attachments"}
	defaultBodyProps = []string{"partId", "blobId", "size", "name", "type", "charset", "disposition", "cid",
		"language", "location"}
	columnProps = map[string]bool{"id": true, "blobId": true, "threadId": true, "mailboxIds": true,
		"keywords": true, "size": true, "receivedAt": true}
	headerProps = map[string]string{"messageId": "Message-Id", "inReplyTo": "In-Reply-To", "references": "References",
		"sender": "Sender", "from": "From", "to": "To", "cc": "Cc", "bcc": "Bcc", "replyTo": "Reply-To",
		"subject": "Subject", "sentAt": "Date"}
	bodyProps = map[string]bool{"hasAttachment": true, "preview": true, "bodyValues": true, "textBody": true,
		"htmlBody": true, "attachments": true, "bodyStructure": true}
)

type emailGetArgs struct {
	getArgs
	BodyProperties      *[]string `json:"bodyProperties"`
	FetchTextBodyValues bool      `json:"fetchTextBodyValues"`
	FetchHTMLBodyValues bool      `json:"fetchHTMLBodyValues"`
	FetchAllBodyValues  bool      `json:"fetchAllBodyValues"`
	MaxBodyValueBytes   int       `json:"maxBodyValueBytes"`
}

func emailGet(c *call, raw json.RawMessage) (any, error) {
	var args emailGetArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	if args.IDs == nil {
		return nil, &methodError{Type: "requestTooLarge", Description: "ids is required for Email/get"}
	}
	if len(*args.IDs) > maxObjectsInGet {
		return nil, errTooLarge
	}
	properties := defaultEmailProps
	if args.Properties != nil {
		properties = *args.Properties
	}
	for _, p := range properties {
		if _, _, _, isHeader, bad := headerProp(p); bad || (!isHeader && !columnProps[p] && headerProps[p] == "" && !bodyProps[p] && p != "headers") {
			return nil, errInvalidArgs("unknown property %q", cut(p, 100))
		}
	}
	bodyProperties := defaultBodyProps
	if args.BodyProperties != nil {
		bodyProperties = *args.BodyProperties
	}
	st, err := c.mailStateOf(a)
	if err != nil {
		return nil, err
	}
	store := c.h.o.Backend.Store()
	rows := []string{}
	notFound := []string{}
	for _, id := range *args.IDs {
		id = c.resolveID(id)
		if r, ok := emailRow(id); ok {
			rows = append(rows, r)
		} else {
			notFound = append(notFound, id)
		}
	}
	items, err := store.MailItems(c.ctx, a.sid(), rows, a.reader)
	if err != nil {
		return nil, err
	}
	byRow := map[string]storage.MailItem{}
	for _, it := range items {
		byRow[it.ID] = it
	}
	needHeader, needBody := false, false
	for _, p := range properties {
		switch {
		case bodyProps[p]:
			needBody = true
		case !columnProps[p]:
			needHeader = true
		}
	}
	valueLimit := 0
	if args.FetchTextBodyValues || args.FetchHTMLBodyValues || args.FetchAllBodyValues || slices.Contains(properties, "preview") {
		valueLimit = maxBodyValueBytes
		if args.MaxBodyValueBytes > 0 {
			valueLimit = min(valueLimit, args.MaxBodyValueBytes)
		}
		if slices.Contains(properties, "preview") {
			valueLimit = max(valueLimit, 16<<10)
		}
		// All messages of one answer together keep at most about 16 MB.
		valueLimit = min(valueLimit, max((16<<20)/max(len(*args.IDs), 1), 16<<10))
	}
	list := []any{}
	for _, id := range *args.IDs {
		id = c.resolveID(id)
		r, ok := emailRow(id)
		if !ok {
			continue
		}
		it, ok := byRow[r]
		if !ok {
			notFound = append(notFound, id)
			continue
		}
		var pm *parsedMsg
		if needHeader || needBody {
			f, err := store.Open(it.Message)
			if err != nil {
				notFound = append(notFound, id)
				continue
			}
			pm = parseMessage(f, parseOpts{body: needBody, valueLimit: valueLimit})
			f.Close()
		}
		obj := emailObject(it, pm, properties, bodyProperties, args, valueLimit)
		list = append(list, obj)
	}
	return map[string]any{"accountId": a.id(), "state": mailState(st), "list": list, "notFound": notFound}, nil
}

// emailObject builds an Email with the properties asked for. pm is nil
// when only stored columns are asked for.
func emailObject(it storage.MailItem, pm *parsedMsg, properties, bodyProperties []string, args emailGetArgs, valueLimit int) map[string]any {
	obj := map[string]any{"id": emailJID(it.ID)}
	for _, p := range properties {
		switch p {
		case "id":
		case "blobId":
			obj[p] = blobOf(it.ID)
		case "threadId":
			obj[p] = it.Thread
		case "mailboxIds":
			obj[p] = map[string]bool{folderJID(it.FolderID): true}
		case "keywords":
			obj[p] = keywordsOf(it.Flags)
		case "size":
			obj[p] = it.Size
		case "receivedAt":
			obj[p] = it.InternalDate.UTC().Format(time.RFC3339)
		default:
			obj[p] = parsedProp(it.ID, pm, p, bodyProperties, args)
		}
	}
	return obj
}

// parsedProp is a property read from the message itself.
func parsedProp(rowID string, pm *parsedMsg, p string, bodyProperties []string, args emailGetArgs) any {
	if pm == nil || !pm.headerOK {
		switch p {
		case "hasAttachment":
			return false
		case "preview":
			return ""
		case "bodyValues":
			return map[string]any{}
		case "textBody", "htmlBody", "attachments", "headers":
			return []any{}
		}
		return nil
	}
	if name, form, all, ok, _ := headerProp(p); ok {
		return headerValue(pm.header, name, form, all)
	}
	switch p {
	case "headers":
		return allHeaders(pm.header)
	case "messageId", "inReplyTo", "references":
		return headerValue(pm.header, headerProps[p], "MessageIds", false)
	case "sender", "from", "to", "cc", "bcc", "replyTo":
		if len(rawValues(pm.header, headerProps[p])) == 0 {
			return nil
		}
		return headerValue(pm.header, headerProps[p], "Addresses", false)
	case "subject":
		return headerValue(pm.header, "Subject", "Text", false)
	case "sentAt":
		return headerValue(pm.header, "Date", "Date", false)
	case "hasAttachment":
		return pm.hasAttachment()
	case "preview":
		return pm.preview()
	case "bodyStructure":
		if pm.root == nil {
			return nil
		}
		return partObject(rowID, pm.root, bodyProperties, true)
	case "textBody", "htmlBody", "attachments":
		list := map[string][]*bodyPart{"textBody": pm.textBody, "htmlBody": pm.htmlBody, "attachments": pm.atts}[p]
		out := []any{}
		for _, bp := range list {
			out = append(out, partObject(rowID, bp, bodyProperties, false))
		}
		return out
	case "bodyValues":
		out := map[string]any{}
		add := func(list []*bodyPart) {
			for _, bp := range list {
				if bp.value == nil && bp.Size > 0 || !strings.HasPrefix(bp.Type, "text/") {
					continue
				}
				out[bp.PartID] = map[string]any{"value": string(bp.value), "isEncodingProblem": bp.encProb, "isTruncated": bp.truncated}
			}
		}
		if args.FetchTextBodyValues || args.FetchAllBodyValues {
			add(pm.textBody)
		}
		if args.FetchHTMLBodyValues || args.FetchAllBodyValues {
			add(pm.htmlBody)
		}
		if args.FetchAllBodyValues {
			var walk func(*bodyPart)
			var leaves []*bodyPart
			walk = func(bp *bodyPart) {
				if bp.multipart() {
					for _, s := range bp.SubParts {
						walk(s)
					}
					return
				}
				leaves = append(leaves, bp)
			}
			if pm.root != nil {
				walk(pm.root)
			}
			add(leaves)
		}
		return out
	}
	return nil
}

// partObject is an EmailBodyPart with the properties asked for.
func partObject(rowID string, bp *bodyPart, properties []string, sub bool) map[string]any {
	obj := map[string]any{}
	str := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	for _, p := range properties {
		if name, form, all, ok, bad := headerProp(p); ok && !bad {
			obj[p] = headerValue(bp.Header, name, form, all)
			continue
		}
		switch p {
		case "partId":
			if bp.multipart() {
				obj[p] = nil
			} else {
				obj[p] = bp.PartID
			}
		case "blobId":
			if bp.multipart() {
				obj[p] = nil
			} else {
				obj[p] = partBlob(rowID, bp.PartID)
			}
		case "size":
			obj[p] = bp.Size
		case "headers":
			obj[p] = allHeaders(bp.Header)
		case "name":
			obj[p] = str(bp.Name)
		case "type":
			obj[p] = bp.Type
		case "charset":
			obj[p] = str(bp.Charset)
		case "disposition":
			obj[p] = str(bp.Disposition)
		case "cid":
			obj[p] = str(bp.Cid)
		case "language":
			if bp.Language == nil {
				obj[p] = nil
			} else {
				obj[p] = bp.Language
			}
		case "location":
			obj[p] = str(bp.Location)
		case "subParts":
		}
	}
	if sub && bp.multipart() {
		subs := []any{}
		for _, s := range bp.SubParts {
			subs = append(subs, partObject(rowID, s, properties, true))
		}
		obj["subParts"] = subs
	}
	return obj
}

// ---- changes ----

func emailChanges(c *call, raw json.RawMessage) (any, error) {
	var args changesArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	msgs, _, res, err := c.changes(a, args)
	if err != nil {
		return nil, err
	}
	msgs, more, newSeq, err := limitChanges(msgs, args.MaxChanges)
	if err != nil {
		return nil, err
	}
	if more {
		st, _ := c.mailStateOf(a)
		st.ModSeq = newSeq
		res.NewState = mailState(st)
		res.HasMoreChanges = true
	}
	res.Created, res.Updated, res.Destroyed = splitChanges(msgs, emailJID)
	return res, nil
}

// limitChanges keeps whole change counters up to maxChanges changes;
// more tells whether some were left out, seq is the last one kept.
func limitChanges(list []storage.MailChange, maxChanges *int) (out []storage.MailChange, more bool, seq int64, err error) {
	if maxChanges == nil || len(list) <= *maxChanges {
		return list, false, 0, nil
	}
	if *maxChanges <= 0 {
		return nil, false, 0, errInvalidArgs("maxChanges must be positive")
	}
	cutAt := -1
	for i := 0; i < len(list) && i < *maxChanges; i++ {
		if i+1 == len(list) || list[i+1].ModSeq != list[i].ModSeq {
			cutAt = i
		}
	}
	if cutAt < 0 {
		return nil, false, 0, errCannotCalc
	}
	return list[:cutAt+1], true, list[cutAt].ModSeq, nil
}

// ---- threads ----

func threadGet(c *call, raw json.RawMessage) (any, error) {
	var args getArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	if args.IDs == nil {
		return nil, &methodError{Type: "requestTooLarge", Description: "ids is required for Thread/get"}
	}
	if len(*args.IDs) > maxObjectsInGet {
		return nil, errTooLarge
	}
	st, err := c.mailStateOf(a)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, id := range *args.IDs {
		if validID(id) {
			ids = append(ids, id)
		}
	}
	var items []storage.MailItem
	if len(ids) > 0 {
		if items, err = c.h.o.Backend.Store().QueryMail(c.ctx, a.sid(), storage.MailFilter{Threads: ids}, a.reader); err != nil {
			return nil, err
		}
	}
	members := map[string][]storage.MailItem{}
	for _, it := range items {
		members[it.Thread] = append(members[it.Thread], it)
	}
	list, notFound := []any{}, []string{}
	for _, id := range *args.IDs {
		m := members[id]
		if len(m) == 0 {
			notFound = append(notFound, id)
			continue
		}
		slices.SortFunc(m, func(x, y storage.MailItem) int {
			if d := x.InternalDate.Compare(y.InternalDate); d != 0 {
				return d
			}
			return strings.Compare(x.ID, y.ID)
		})
		eids := make([]string, len(m))
		for i, it := range m {
			eids[i] = emailJID(it.ID)
		}
		list = append(list, map[string]any{"id": id, "emailIds": eids})
	}
	return map[string]any{"accountId": a.id(), "state": mailState(st), "list": list, "notFound": notFound}, nil
}

func threadChanges(c *call, raw json.RawMessage) (any, error) {
	var args changesArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	msgs, _, res, err := c.changes(a, args)
	if err != nil {
		return nil, err
	}
	touched := map[string]bool{}
	allNew := map[string]bool{}
	for _, m := range msgs {
		if m.ThreadOnly {
			touched[m.Thread] = true
			allNew[m.Thread] = false
			continue
		}
		if _, seen := touched[m.Thread]; !seen {
			allNew[m.Thread] = true
		}
		touched[m.Thread] = true
		if !m.Created {
			allNew[m.Thread] = false
		}
	}
	var threads []string
	for t := range touched {
		threads = append(threads, t)
	}
	slices.Sort(threads)
	var items []storage.MailItem
	if len(threads) > 0 {
		if items, err = c.h.o.Backend.Store().QueryMail(c.ctx, a.sid(), storage.MailFilter{Threads: threads}, a.reader); err != nil {
			return nil, err
		}
	}
	exists := map[string]bool{}
	for _, it := range items {
		exists[it.Thread] = true
	}
	res.Created, res.Updated, res.Destroyed = []string{}, []string{}, []string{}
	for _, t := range threads {
		switch {
		case !exists[t]:
			if !allNew[t] {
				res.Destroyed = append(res.Destroyed, t)
			}
		case allNew[t]:
			res.Created = append(res.Created, t)
		default:
			res.Updated = append(res.Updated, t)
		}
	}
	if args.MaxChanges != nil && *args.MaxChanges > 0 && len(res.Created)+len(res.Updated)+len(res.Destroyed) > *args.MaxChanges {
		return nil, errCannotCalc
	}
	return res, nil
}

// ---- query ----

type emailFilter struct {
	Operator   string        `json:"operator"`
	Conditions []emailFilter `json:"conditions"`

	InMailbox               *string  `json:"inMailbox"`
	InMailboxOtherThan      []string `json:"inMailboxOtherThan"`
	Before                  *string  `json:"before"`
	After                   *string  `json:"after"`
	MinSize                 *int64   `json:"minSize"`
	MaxSize                 *int64   `json:"maxSize"`
	AllInThreadHaveKeyword  *string  `json:"allInThreadHaveKeyword"`
	SomeInThreadHaveKeyword *string  `json:"someInThreadHaveKeyword"`
	NoneInThreadHaveKeyword *string  `json:"noneInThreadHaveKeyword"`
	HasKeyword              *string  `json:"hasKeyword"`
	NotKeyword              *string  `json:"notKeyword"`
	HasAttachment           *bool    `json:"hasAttachment"`
	Text                    *string  `json:"text"`
	From                    *string  `json:"from"`
	To                      *string  `json:"to"`
	Cc                      *string  `json:"cc"`
	Bcc                     *string  `json:"bcc"`
	Subject                 *string  `json:"subject"`
	Body                    *string  `json:"body"`
	Header                  []string `json:"header"`
}

var sortOptions = []string{"receivedAt", "sentAt", "size", "from", "to", "subject", "hasKeyword",
	"allInThreadHaveKeyword", "someInThreadHaveKeyword"}

// matcher evaluates a filter on messages; reading message files is
// bounded by a budget.
type matcher struct {
	c       *call
	a       account
	threads map[string][]storage.MailItem
	bytes   int64
	until   time.Time
	over    bool
	cache   map[string]*parsedMsg
	// index holds the full-text index's answer per searched text.
	index map[[2]string]*storage.TextMatch
}

func (m *matcher) parse(it storage.MailItem, body bool) *parsedMsg {
	key := it.ID
	if body {
		key += "/b"
	}
	if pm, ok := m.cache[key]; ok {
		return pm
	}
	if m.bytes <= 0 || time.Now().After(m.until) {
		m.over = true
		return nil
	}
	f, err := m.c.h.o.Backend.Store().Open(it.Message)
	if err != nil {
		return nil
	}
	defer f.Close()
	pm := parseMessage(f, parseOpts{body: body, valueLimit: 0})
	m.bytes -= pm.read
	m.cache[key] = pm
	return pm
}

// bodyMatch looks for text in the message's text parts and header.
func (m *matcher) bodyMatch(it storage.MailItem, text string, withHeader bool) bool {
	// The full-text index answers for the messages it has seen (words and
	// beginnings of words); others are read within the budget.
	field, fname := storage.TextBody, "body"
	if withHeader {
		field, fname = storage.TextAll, "all"
	}
	k := [2]string{fname, text}
	tm, asked := m.index[k]
	if !asked {
		tm, _ = m.c.h.o.Backend.Store().SearchText(m.c.ctx, m.a.sid(), text, field)
		if m.index == nil {
			m.index = map[[2]string]*storage.TextMatch{}
		}
		m.index[k] = tm
	}
	if ok, known := tm.Has(it.Message); known {
		return ok
	}
	if m.bytes <= 0 || time.Now().After(m.until) {
		m.over = true
		return false
	}
	f, err := m.c.h.o.Backend.Store().Open(it.Message)
	if err != nil {
		return false
	}
	defer f.Close()
	cr := &counter{r: io.LimitReader(f, maxScanBytes)}
	e, err := gomessageRead(cr)
	ok := false
	if e != nil {
		ok = msgtext.MatchEntity(e, strings.ToLower(text), withHeader)
	}
	m.bytes -= cr.n
	return ok
}

func contains(hay, needle string) bool {
	return strings.Contains(strings.ToLower(hay), strings.ToLower(needle))
}

func (m *matcher) addrMatch(it storage.MailItem, key, text string) bool {
	if key == "From" && it.HeaderKnown {
		return contains(it.From, text)
	}
	pm := m.parse(it, false)
	if pm == nil || !pm.headerOK {
		return false
	}
	for _, raw := range rawValues(pm.header, key) {
		if contains(asText(raw), text) {
			return true
		}
	}
	return false
}

func (m *matcher) match(f *emailFilter, it storage.MailItem) (bool, error) {
	if f.Operator != "" {
		switch f.Operator {
		case "AND", "OR", "NOT":
		default:
			return false, &methodError{Type: "unsupportedFilter", Description: "unknown operator " + cut(f.Operator, 20)}
		}
		for i := range f.Conditions {
			ok, err := m.match(&f.Conditions[i], it)
			if err != nil {
				return false, err
			}
			switch {
			case f.Operator == "AND" && !ok:
				return false, nil
			case f.Operator == "OR" && ok:
				return true, nil
			case f.Operator == "NOT" && ok:
				return false, nil
			}
		}
		return f.Operator != "OR", nil
	}
	if f.InMailbox != nil {
		r, _ := folderRow(*f.InMailbox)
		if it.FolderID != r {
			return false, nil
		}
	}
	for _, x := range f.InMailboxOtherThan {
		if r, _ := folderRow(x); it.FolderID == r {
			return false, nil
		}
	}
	if f.Before != nil || f.After != nil {
		for _, d := range []*string{f.Before, f.After} {
			if d == nil {
				continue
			}
			t, err := time.Parse(time.RFC3339, *d)
			if err != nil {
				return false, &methodError{Type: "unsupportedFilter", Description: "dates are in RFC 3339 form"}
			}
			if d == f.Before && !it.InternalDate.Before(t) || d == f.After && it.InternalDate.Before(t) {
				return false, nil
			}
		}
	}
	if f.MinSize != nil && it.Size < *f.MinSize || f.MaxSize != nil && it.Size >= *f.MaxSize {
		return false, nil
	}
	if f.HasKeyword != nil && !hasKeyword(it, *f.HasKeyword) || f.NotKeyword != nil && hasKeyword(it, *f.NotKeyword) {
		return false, nil
	}
	for _, tk := range []struct {
		kw   *string
		mode string
	}{{f.AllInThreadHaveKeyword, "all"}, {f.SomeInThreadHaveKeyword, "some"}, {f.NoneInThreadHaveKeyword, "none"}} {
		if tk.kw == nil {
			continue
		}
		n := 0
		members := m.threads[it.Thread]
		for _, x := range members {
			if hasKeyword(x, *tk.kw) {
				n++
			}
		}
		switch {
		case tk.mode == "all" && n != len(members), tk.mode == "some" && n == 0, tk.mode == "none" && n > 0:
			return false, nil
		}
	}
	if f.Subject != nil {
		subj := it.Subject
		if !it.HeaderKnown {
			if pm := m.parse(it, false); pm != nil && pm.headerOK {
				subj = asText(strings.Join(rawValues(pm.header, "Subject"), " "))
			}
		}
		if !contains(subj, *f.Subject) {
			return false, nil
		}
	}
	for _, ac := range []struct {
		v   *string
		key string
	}{{f.From, "From"}, {f.To, "To"}, {f.Cc, "Cc"}, {f.Bcc, "Bcc"}} {
		if ac.v != nil && !m.addrMatch(it, ac.key, *ac.v) {
			return false, nil
		}
	}
	if len(f.Header) > 0 {
		if len(f.Header) > 2 {
			return false, &methodError{Type: "unsupportedFilter", Description: "header takes a name and maybe a value"}
		}
		pm := m.parse(it, false)
		if pm == nil || !pm.headerOK {
			return false, nil
		}
		vals := rawValues(pm.header, f.Header[0])
		if len(vals) == 0 {
			return false, nil
		}
		if len(f.Header) == 2 && !slices.ContainsFunc(vals, func(v string) bool { return contains(asText(v), f.Header[1]) }) {
			return false, nil
		}
	}
	if f.HasAttachment != nil {
		pm := m.parse(it, true)
		if pm == nil || pm.hasAttachment() != *f.HasAttachment {
			return false, nil
		}
	}
	if f.Text != nil {
		if !contains(it.Subject, *f.Text) && !contains(it.From, *f.Text) && !contains(it.To, *f.Text) && !m.bodyMatch(it, *f.Text, true) {
			return false, nil
		}
	}
	if f.Body != nil && !m.bodyMatch(it, *f.Body, false) {
		return false, nil
	}
	return true, nil
}

// needsThreads tells whether a filter looks at whole conversations.
func (f *emailFilter) needsThreads() bool {
	if f.AllInThreadHaveKeyword != nil || f.SomeInThreadHaveKeyword != nil || f.NoneInThreadHaveKeyword != nil {
		return true
	}
	for i := range f.Conditions {
		if f.Conditions[i].needsThreads() {
			return true
		}
	}
	return false
}

// storageFilter narrows the stored messages read for a top-level
// condition (or AND of conditions) where the store can.
func (f *emailFilter) storageFilter() storage.MailFilter {
	var sf storage.MailFilter
	conds := []*emailFilter{f}
	if f.Operator == "AND" {
		conds = nil
		for i := range f.Conditions {
			conds = append(conds, &f.Conditions[i])
		}
	} else if f.Operator != "" {
		return sf
	}
	for _, x := range conds {
		if x.Operator != "" {
			continue
		}
		if x.InMailbox != nil {
			if r, ok := folderRow(*x.InMailbox); ok {
				sf.FolderIDs = []string{r}
			}
		}
	}
	return sf
}

func emailQuery(c *call, raw json.RawMessage) (any, error) {
	var args queryArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	var filter emailFilter
	if len(args.Filter) > 0 && string(args.Filter) != "null" {
		if err := json.Unmarshal(args.Filter, &filter); err != nil {
			return nil, &methodError{Type: "unsupportedFilter", Description: cut(err.Error(), 200)}
		}
	}
	for _, s := range args.Sort {
		if !slices.Contains(sortOptions, s.Property) {
			return nil, &methodError{Type: "unsupportedSort", Description: cut(s.Property, 50)}
		}
	}
	st, err := c.mailStateOf(a)
	if err != nil {
		return nil, err
	}
	store := c.h.o.Backend.Store()
	m := &matcher{c: c, a: a, bytes: c.h.o.SearchBytes, until: time.Now().Add(c.h.o.SearchTime), cache: map[string]*parsedMsg{}}
	needThreads := filter.needsThreads() || slices.ContainsFunc(args.Sort, func(s comparator) bool {
		return strings.HasSuffix(s.Property, "InThreadHaveKeyword")
	})
	var items []storage.MailItem
	if needThreads {
		items, err = store.QueryMail(c.ctx, a.sid(), storage.MailFilter{}, a.reader)
		if err != nil {
			return nil, err
		}
		m.threads = map[string][]storage.MailItem{}
		for _, it := range items {
			m.threads[it.Thread] = append(m.threads[it.Thread], it)
		}
	} else {
		items, err = store.QueryMail(c.ctx, a.sid(), filter.storageFilter(), a.reader)
		if err != nil {
			return nil, err
		}
	}
	var match []storage.MailItem
	for _, it := range items {
		ok, err := m.match(&filter, it)
		if err != nil {
			return nil, err
		}
		if m.over {
			return nil, &methodError{Type: "unsupportedFilter",
				Description: "the search reads too much mail at once; narrow it down by mailbox or date"}
		}
		if ok {
			match = append(match, it)
		}
	}
	sortItems(match, args.Sort, m.threads)
	if args.CollapseThreads {
		seen := map[string]bool{}
		match = slices.DeleteFunc(match, func(it storage.MailItem) bool {
			if seen[it.Thread] {
				return true
			}
			seen[it.Thread] = true
			return false
		})
	}
	ids := make([]string, len(match))
	for i, it := range match {
		ids[i] = emailJID(it.ID)
	}
	page, pos, err := window(ids, args)
	if err != nil {
		return nil, err
	}
	res := map[string]any{"accountId": a.id(), "queryState": mailState(st), "canCalculateChanges": false,
		"position": pos, "ids": page, "collapseThreads": args.CollapseThreads}
	if args.CalculateTotal {
		res["total"] = len(ids)
	}
	if args.Limit != nil && *args.Limit > maxQueryLimit {
		res["limit"] = maxQueryLimit
	}
	return res, nil
}

func sentOf(it storage.MailItem) time.Time {
	if it.SentAt.IsZero() {
		return it.InternalDate
	}
	return it.SentAt
}

func sortItems(list []storage.MailItem, sorts []comparator, threads map[string][]storage.MailItem) {
	if len(sorts) == 0 {
		f := false
		sorts = []comparator{{Property: "receivedAt", IsAscending: &f}}
	}
	threadHas := func(it storage.MailItem, kw string, all bool) bool {
		members := threads[it.Thread]
		n := 0
		for _, x := range members {
			if hasKeyword(x, kw) {
				n++
			}
		}
		if all {
			return n == len(members) && n > 0
		}
		return n > 0
	}
	b2i := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(list, func(x, y storage.MailItem) int {
		for _, s := range sorts {
			var d int
			switch s.Property {
			case "receivedAt":
				d = x.InternalDate.Compare(y.InternalDate)
			case "sentAt":
				d = sentOf(x).Compare(sentOf(y))
			case "size":
				d = int(min(max(x.Size-y.Size, -1), 1))
			case "from":
				d = strings.Compare(strings.ToLower(x.From), strings.ToLower(y.From))
			case "to":
				d = strings.Compare(strings.ToLower(x.To), strings.ToLower(y.To))
			case "subject":
				d = strings.Compare(baseSubject(x.Subject), baseSubject(y.Subject))
			case "hasKeyword":
				d = b2i(hasKeyword(x, s.Keyword)) - b2i(hasKeyword(y, s.Keyword))
			case "allInThreadHaveKeyword":
				d = b2i(threadHas(x, s.Keyword, true)) - b2i(threadHas(y, s.Keyword, true))
			case "someInThreadHaveKeyword":
				d = b2i(threadHas(x, s.Keyword, false)) - b2i(threadHas(y, s.Keyword, false))
			}
			if !s.asc() {
				d = -d
			}
			if d != 0 {
				return d
			}
		}
		return strings.Compare(y.ID, x.ID)
	})
}

// baseSubject is a subject without "Re:", "Fwd:" and the like, in lower
// case, for sorting.
func baseSubject(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	for {
		t := s
		for _, p := range []string{"re:", "fwd:", "fw:", "aw:", "wg:"} {
			t = strings.TrimSpace(strings.TrimPrefix(t, p))
		}
		if t == s {
			return s
		}
		s = t
	}
}

// ---- search snippets ----

func snippetGet(c *call, raw json.RawMessage) (any, error) {
	var args struct {
		AccountID string          `json:"accountId"`
		Filter    json.RawMessage `json:"filter"`
		EmailIDs  []string        `json:"emailIds"`
	}
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	if len(args.EmailIDs) > maxObjectsInGet {
		return nil, errTooLarge
	}
	var filter emailFilter
	if len(args.Filter) > 0 && string(args.Filter) != "null" {
		if err := json.Unmarshal(args.Filter, &filter); err != nil {
			return nil, &methodError{Type: "unsupportedFilter", Description: cut(err.Error(), 200)}
		}
	}
	terms := filter.terms()
	var rows []string
	for _, id := range args.EmailIDs {
		if r, ok := emailRow(id); ok {
			rows = append(rows, r)
		}
	}
	items, err := c.h.o.Backend.Store().MailItems(c.ctx, a.sid(), rows, a.reader)
	if err != nil {
		return nil, err
	}
	byRow := map[string]storage.MailItem{}
	for _, it := range items {
		byRow[it.ID] = it
	}
	list, notFound := []any{}, []string{}
	for _, id := range args.EmailIDs {
		r, _ := emailRow(id)
		it, ok := byRow[r]
		if !ok {
			notFound = append(notFound, id)
			continue
		}
		var subject, preview any
		if s := highlight(it.Subject, terms); s != "" {
			subject = s
		}
		if len(terms) > 0 {
			if f, err := c.h.o.Backend.Store().Open(it.Message); err == nil {
				pm := parseMessage(f, parseOpts{body: true, valueLimit: 64 << 10})
				f.Close()
				if s := highlightPreview(pm, terms); s != "" {
					preview = s
				}
			}
		}
		list = append(list, map[string]any{"emailId": id, "subject": subject, "preview": preview})
	}
	return map[string]any{"accountId": a.id(), "list": list, "notFound": notFound}, nil
}

// terms are the words a filter looks for in text.
func (f *emailFilter) terms() []string {
	var out []string
	for _, s := range []*string{f.Text, f.Subject, f.Body} {
		if s != nil && strings.TrimSpace(*s) != "" {
			out = append(out, strings.TrimSpace(*s))
		}
	}
	for i := range f.Conditions {
		if f.Operator != "NOT" {
			out = append(out, f.Conditions[i].terms()...)
		}
	}
	return out
}

// foldIndex finds t in s from byte from on, ignoring case, and returns
// where the match starts and ends in s (-1 when there is none). Case
// folding may change byte lengths, so the match is measured in s itself.
func foldIndex(s, t string, from int) (int, int) {
	if t == "" {
		return -1, -1
	}
	for i := from; i < len(s); {
		j, k := i, 0
		for k < len(t) && j < len(s) {
			r1, n1 := utf8.DecodeRuneInString(s[j:])
			r2, n2 := utf8.DecodeRuneInString(t[k:])
			if !equalFold(r1, r2) {
				break
			}
			j, k = j+n1, k+n2
		}
		if k == len(t) {
			return i, j
		}
		_, n := utf8.DecodeRuneInString(s[i:])
		i += n
	}
	return -1, -1
}

// highlight marks the terms in s (HTML-escaped) with <mark>; "" when none
// is in it.
func highlight(s string, terms []string) string {
	if len(terms) == 0 || s == "" {
		return ""
	}
	type span struct{ a, b int }
	var spans []span
	for _, t := range terms {
		for i := 0; ; {
			a, b := foldIndex(s, t, i)
			if a < 0 {
				break
			}
			spans = append(spans, span{a, b})
			i = b
		}
	}
	if len(spans) == 0 {
		return ""
	}
	slices.SortFunc(spans, func(x, y span) int { return x.a - y.a })
	var b strings.Builder
	pos := 0
	for _, sp := range spans {
		if sp.a < pos {
			continue
		}
		b.WriteString(htmlEscape(s[pos:sp.a]))
		b.WriteString("<mark>")
		b.WriteString(htmlEscape(s[sp.a:sp.b]))
		b.WriteString("</mark>")
		pos = sp.b
	}
	b.WriteString(htmlEscape(s[pos:]))
	return b.String()
}

func highlightPreview(pm *parsedMsg, terms []string) string {
	var text strings.Builder
	for _, p := range pm.textBody {
		text.Write(p.value)
		text.WriteByte(' ')
	}
	s := strings.Join(strings.Fields(text.String()), " ")
	for _, t := range terms {
		if i, j := foldIndex(s, t, 0); i >= 0 {
			start := max(i-60, 0)
			for start > 0 && !utf8RuneStart(s[start]) {
				start--
			}
			end := min(j+140, len(s))
			for end < len(s) && !utf8RuneStart(s[end]) {
				end++
			}
			return highlight(s[start:end], terms)
		}
	}
	return ""
}

func equalFold(a, b rune) bool {
	if a == b {
		return true
	}
	for f := unicode.SimpleFold(a); f != a; f = unicode.SimpleFold(f) {
		if f == b {
			return true
		}
	}
	return false
}

func utf8RuneStart(b byte) bool { return b&0xC0 != 0x80 }

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}
