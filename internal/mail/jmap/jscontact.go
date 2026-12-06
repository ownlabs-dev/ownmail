package jmap

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-vcard"
)

// Contacts as JSContact cards (RFC 9553), read from and written to the
// vCards of the address books (after RFC 9555). The parts mapped are those
// people and programs use: the name and its components, nicknames, the
// organisation and titles, e-mail addresses, phone numbers, postal
// addresses, the birthday, notes, links and the kind. Writing changes only
// these fields of the vCard; every other line (photos, fields of other
// programs) stays as it was.

// Contexts and their vCard TYPE values.
func contextsOf(f *vcard.Field) map[string]any {
	out := map[string]any{}
	for _, t := range f.Params.Types() {
		switch strings.ToLower(t) {
		case "home":
			out["private"] = true
		case "work":
			out["work"] = true
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func prefOf(f *vcard.Field) int {
	if v := f.Params.Get(vcard.ParamPreferred); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 100 {
			return n
		}
	}
	for _, t := range f.Params.Types() {
		if strings.EqualFold(t, "pref") {
			return 1
		}
	}
	return 0
}

func keyed(prefix string, i int) string { return prefix + strconv.Itoa(i+1) }

var bdayRe = regexp.MustCompile(`^(?:(\d{4})|--)-?(\d{2})-?(\d{2})$`)

// partialDate reads a vCard date (1990-05-03, 19900503, --0503).
func partialDate(s string) map[string]any {
	m := bdayRe.FindStringSubmatch(strings.TrimSpace(strings.SplitN(s, "T", 2)[0]))
	if m == nil {
		return nil
	}
	d := map[string]any{"@type": "PartialDate"}
	if m[1] != "" {
		y, _ := strconv.Atoi(m[1])
		d["year"] = y
	}
	mo, _ := strconv.Atoi(m[2])
	da, _ := strconv.Atoi(m[3])
	d["month"], d["day"] = mo, da
	return d
}

// cardToJS is the JSContact card of a vCard.
func cardToJS(card vcard.Card) map[string]any {
	js := map[string]any{"@type": "Card", "version": "1.0", "uid": card.Value(vcard.FieldUID), "kind": "individual"}
	switch strings.ToLower(card.Value(vcard.FieldKind)) {
	case "org":
		js["kind"] = "org"
	case "group":
		js["kind"] = "group"
	case "location":
		js["kind"] = "location"
	}
	if strings.EqualFold(card.Value("X-ADDRESSBOOKSERVER-KIND"), "group") {
		js["kind"] = "group"
	}

	name := map[string]any{"@type": "Name"}
	var comps []any
	if n := card.Name(); n != nil {
		add := func(kind, v string) {
			for _, part := range strings.Split(v, ",") {
				if part = strings.TrimSpace(part); part != "" {
					comps = append(comps, map[string]any{"kind": kind, "value": part})
				}
			}
		}
		add("title", n.HonorificPrefix)
		add("given", n.GivenName)
		add("given2", n.AdditionalName)
		add("surname", n.FamilyName)
		add("credential", n.HonorificSuffix)
	}
	if len(comps) > 0 {
		name["components"] = comps
	}
	if fn := card.Value(vcard.FieldFormattedName); fn != "" {
		name["full"] = fn
	}
	if len(name) > 1 {
		js["name"] = name
	}
	if list := card[vcard.FieldNickname]; len(list) > 0 {
		nicks := map[string]any{}
		i := 0
		for _, f := range list {
			for _, v := range strings.Split(f.Value, ",") {
				if v = strings.TrimSpace(v); v != "" {
					nicks[keyed("n", i)] = map[string]any{"name": v}
					i++
				}
			}
		}
		if len(nicks) > 0 {
			js["nicknames"] = nicks
		}
	}
	if list := card[vcard.FieldOrganization]; len(list) > 0 {
		orgs := map[string]any{}
		for i, f := range list {
			parts := strings.Split(f.Value, ";")
			o := map[string]any{"name": parts[0]}
			var units []any
			for _, u := range parts[1:] {
				if u != "" {
					units = append(units, map[string]any{"name": u})
				}
			}
			if len(units) > 0 {
				o["units"] = units
			}
			orgs[keyed("o", i)] = o
		}
		js["organizations"] = orgs
	}
	titles := map[string]any{}
	for i, f := range card[vcard.FieldTitle] {
		titles[keyed("t", i)] = map[string]any{"name": f.Value, "kind": "title"}
	}
	for i, f := range card[vcard.FieldRole] {
		titles[keyed("r", i)] = map[string]any{"name": f.Value, "kind": "role"}
	}
	if len(titles) > 0 {
		js["titles"] = titles
	}
	if list := card[vcard.FieldEmail]; len(list) > 0 {
		emails := map[string]any{}
		for i, f := range list {
			e := map[string]any{"address": f.Value}
			if c := contextsOf(f); c != nil {
				e["contexts"] = c
			}
			if p := prefOf(f); p > 0 {
				e["pref"] = p
			}
			emails[keyed("e", i)] = e
		}
		js["emails"] = emails
	}
	if list := card[vcard.FieldTelephone]; len(list) > 0 {
		phones := map[string]any{}
		for i, f := range list {
			p := map[string]any{"number": strings.TrimPrefix(f.Value, "tel:")}
			if c := contextsOf(f); c != nil {
				p["contexts"] = c
			}
			features := map[string]any{}
			for _, t := range f.Params.Types() {
				switch t = strings.ToLower(t); t {
				case "cell":
					features["mobile"] = true
				case "voice", "fax", "pager", "text", "video", "textphone":
					features[t] = true
				}
			}
			if len(features) > 0 {
				p["features"] = features
			}
			if n := prefOf(f); n > 0 {
				p["pref"] = n
			}
			phones[keyed("p", i)] = p
		}
		js["phones"] = phones
	}
	if list := card.Addresses(); len(list) > 0 {
		addrs := map[string]any{}
		for i, a := range list {
			var comps []any
			for _, c := range [][2]string{{"postOfficeBox", a.PostOfficeBox}, {"apartment", a.ExtendedAddress}, {"name", a.StreetAddress},
				{"locality", a.Locality}, {"region", a.Region}, {"postcode", a.PostalCode}, {"country", a.Country}} {
				if c[1] != "" {
					comps = append(comps, map[string]any{"kind": c[0], "value": c[1]})
				}
			}
			ad := map[string]any{"components": comps}
			if c := contextsOf(a.Field); c != nil {
				ad["contexts"] = c
			}
			if l := a.Params.Get("LABEL"); l != "" {
				ad["full"] = l
			}
			if n := prefOf(a.Field); n > 0 {
				ad["pref"] = n
			}
			addrs[keyed("a", i)] = ad
		}
		js["addresses"] = addrs
	}
	ann := map[string]any{}
	if d := partialDate(card.Value(vcard.FieldBirthday)); d != nil {
		ann["birth"] = map[string]any{"kind": "birth", "date": d}
	}
	if d := partialDate(card.Value(vcard.FieldAnniversary)); d != nil {
		ann["wedding"] = map[string]any{"kind": "wedding", "date": d}
	}
	if len(ann) > 0 {
		js["anniversaries"] = ann
	}
	if list := card[vcard.FieldNote]; len(list) > 0 {
		notes := map[string]any{}
		for i, f := range list {
			notes[keyed("note", i)] = map[string]any{"note": f.Value}
		}
		js["notes"] = notes
	}
	if list := card[vcard.FieldURL]; len(list) > 0 {
		links := map[string]any{}
		for i, f := range list {
			l := map[string]any{"uri": f.Value}
			if c := contextsOf(f); c != nil {
				l["contexts"] = c
			}
			links[keyed("l", i)] = l
		}
		js["links"] = links
	}
	if rev := card.Value(vcard.FieldRevision); rev != "" {
		for _, layout := range []string{"20060102T150405Z", time.RFC3339, "2006-01-02T15:04:05Z"} {
			if t, err := time.Parse(layout, rev); err == nil {
				js["updated"] = t.UTC().Format(time.RFC3339)
				break
			}
		}
	}
	return js
}

// The properties this mapping writes; the others of a card are refused
// when set (so nothing a program writes is lost silently), except those
// that only describe the card.
var jsWritable = map[string]bool{"@type": true, "version": true, "uid": true, "kind": true, "name": true, "nicknames": true,
	"organizations": true, "titles": true, "emails": true, "phones": true, "addresses": true, "anniversaries": true,
	"notes": true, "links": true, "created": true, "updated": true, "prodId": true, "language": true}

// The vCard fields the mapping owns: replaced from the card, all others
// kept.
var vcardOwned = []string{vcard.FieldFormattedName, vcard.FieldName, vcard.FieldNickname, vcard.FieldOrganization,
	vcard.FieldTitle, vcard.FieldRole, vcard.FieldEmail, vcard.FieldTelephone, vcard.FieldAddress, vcard.FieldBirthday,
	vcard.FieldAnniversary, vcard.FieldNote, vcard.FieldURL, vcard.FieldKind}

func obj(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// sortedKeys gives a map's entries in a stable order: by pref, then key.
func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	pref := func(k string) float64 {
		if n, ok := obj(m[k])["pref"].(float64); ok {
			return n
		}
		if n, ok := obj(m[k])["pref"].(int); ok {
			return float64(n)
		}
		return 1000
	}
	sort.Slice(keys, func(i, j int) bool {
		if pi, pj := pref(keys[i]), pref(keys[j]); pi != pj {
			return pi < pj
		}
		return keys[i] < keys[j]
	})
	return keys
}

func typeParams(contexts any, extra ...string) vcard.Params {
	p := vcard.Params{}
	var types []string
	for k, on := range obj(contexts) {
		if on != true {
			continue
		}
		switch k {
		case "private":
			types = append(types, "home")
		case "work":
			types = append(types, "work")
		}
	}
	sort.Strings(types)
	types = append(types, extra...)
	if len(types) > 0 {
		p[vcard.ParamType] = types
	}
	return p
}

func number(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), n == float64(int(n))
	case int:
		return n, true
	}
	return 0, false
}

// jsToCard writes a JSContact card into a vCard (an existing one keeps
// its other lines). It returns a description of what is not valid.
func jsToCard(js map[string]any, card vcard.Card) string {
	for k := range js {
		if !jsWritable[k] {
			return "the property " + k + " can't be stored"
		}
	}
	if t, ok := js["@type"]; ok && t != "Card" {
		return "@type must be Card"
	}
	for _, k := range vcardOwned {
		delete(card, k)
	}
	add := func(key, value string, params vcard.Params) {
		card.Add(key, &vcard.Field{Value: value, Params: params})
	}
	switch k := str(js["kind"]); k {
	case "", "individual":
	case "org", "group", "location":
		add(vcard.FieldKind, k, nil)
	default:
		return "the kind " + k + " is not known"
	}

	var given, given2, surname, title, credential []string
	name := obj(js["name"])
	if js["name"] != nil && name == nil {
		return "name must be an object"
	}
	comps, _ := name["components"].([]any)
	for _, c := range comps {
		cm := obj(c)
		v := strings.TrimSpace(str(cm["value"]))
		if v == "" {
			continue
		}
		switch str(cm["kind"]) {
		case "given":
			given = append(given, v)
		case "given2":
			given2 = append(given2, v)
		case "surname", "surname2":
			surname = append(surname, v)
		case "title":
			title = append(title, v)
		case "credential", "generation":
			credential = append(credential, v)
		}
	}
	full := strings.TrimSpace(str(name["full"]))
	if len(given)+len(given2)+len(surname)+len(title)+len(credential) > 0 {
		card.SetName(&vcard.Name{GivenName: strings.Join(given, ","), AdditionalName: strings.Join(given2, ","),
			FamilyName: strings.Join(surname, ","), HonorificPrefix: strings.Join(title, ","), HonorificSuffix: strings.Join(credential, ",")})
		if full == "" {
			full = strings.TrimSpace(strings.Join(append(append(append([]string{}, given...), given2...), surname...), " "))
		}
	}
	for _, k := range sortedKeys(obj(js["nicknames"])) {
		if v := strings.TrimSpace(str(obj(obj(js["nicknames"])[k])["name"])); v != "" {
			add(vcard.FieldNickname, v, nil)
		}
	}
	orgs := obj(js["organizations"])
	for _, k := range sortedKeys(orgs) {
		o := obj(orgs[k])
		parts := []string{str(o["name"])}
		units, _ := o["units"].([]any)
		for _, u := range units {
			parts = append(parts, str(obj(u)["name"]))
		}
		if strings.Join(parts, "") != "" {
			add(vcard.FieldOrganization, strings.Join(parts, ";"), nil)
		}
	}
	titles := obj(js["titles"])
	for _, k := range sortedKeys(titles) {
		t := obj(titles[k])
		if v := strings.TrimSpace(str(t["name"])); v != "" {
			if str(t["kind"]) == "role" {
				add(vcard.FieldRole, v, nil)
			} else {
				add(vcard.FieldTitle, v, nil)
			}
		}
	}
	emails := obj(js["emails"])
	for _, k := range sortedKeys(emails) {
		e := obj(emails[k])
		addr := strings.TrimSpace(str(e["address"]))
		if addr == "" || strings.ContainsAny(addr, " \r\n<>") || !strings.Contains(addr, "@") || len(addr) > 254 {
			return "emails/" + k + "/address is not an e-mail address"
		}
		p := typeParams(e["contexts"])
		if n, ok := number(e["pref"]); ok && n == 1 {
			p.Add(vcard.ParamType, "pref")
		}
		add(vcard.FieldEmail, addr, p)
	}
	phones := obj(js["phones"])
	for _, k := range sortedKeys(phones) {
		ph := obj(phones[k])
		num := strings.TrimSpace(str(ph["number"]))
		if num == "" || strings.ContainsAny(num, "\r\n") || len(num) > 100 {
			return "phones/" + k + "/number is not valid"
		}
		var extra []string
		for f, on := range obj(ph["features"]) {
			if on != true {
				continue
			}
			switch f {
			case "mobile":
				extra = append(extra, "cell")
			case "voice", "fax", "pager", "text", "video", "textphone":
				extra = append(extra, f)
			}
		}
		sort.Strings(extra)
		add(vcard.FieldTelephone, num, typeParams(ph["contexts"], extra...))
	}
	addrs := obj(js["addresses"])
	for _, k := range sortedKeys(addrs) {
		a := obj(addrs[k])
		va := &vcard.Address{Field: &vcard.Field{Params: typeParams(a["contexts"])}}
		comps, _ := a["components"].([]any)
		var street []string
		for _, c := range comps {
			cm := obj(c)
			v := str(cm["value"])
			switch str(cm["kind"]) {
			case "postOfficeBox":
				va.PostOfficeBox = v
			case "apartment", "room", "floor", "building":
				va.ExtendedAddress = strings.TrimSpace(va.ExtendedAddress + " " + v)
			case "name", "number", "block", "direction", "landmark", "subdistrict", "district":
				street = append(street, v)
			case "locality":
				va.Locality = v
			case "region":
				va.Region = v
			case "postcode":
				va.PostalCode = v
			case "country":
				va.Country = v
			}
		}
		va.StreetAddress = strings.Join(street, " ")
		if len(comps) == 0 && str(a["full"]) != "" {
			va.StreetAddress = str(a["full"])
		}
		card.AddAddress(va)
	}
	anns := obj(js["anniversaries"])
	for _, k := range sortedKeys(anns) {
		an := obj(anns[k])
		d := obj(an["date"])
		mo, ok1 := number(d["month"])
		da, ok2 := number(d["day"])
		if !ok1 || !ok2 || mo < 1 || mo > 12 || da < 1 || da > 31 {
			return "anniversaries/" + k + "/date needs a month and a day"
		}
		v := fmt.Sprintf("--%02d%02d", mo, da)
		if y, ok := number(d["year"]); ok {
			v = fmt.Sprintf("%04d-%02d-%02d", y, mo, da)
		}
		switch str(an["kind"]) {
		case "birth":
			card.SetValue(vcard.FieldBirthday, v)
		case "wedding":
			card.SetValue(vcard.FieldAnniversary, v)
		}
	}
	notes := obj(js["notes"])
	for _, k := range sortedKeys(notes) {
		if v := str(obj(notes[k])["note"]); v != "" {
			add(vcard.FieldNote, v, nil)
		}
	}
	links := obj(js["links"])
	for _, k := range sortedKeys(links) {
		l := obj(links[k])
		u := strings.TrimSpace(str(l["uri"]))
		if u == "" || strings.ContainsAny(u, " \r\n") {
			return "links/" + k + "/uri is not valid"
		}
		add(vcard.FieldURL, u, typeParams(l["contexts"]))
	}
	if full == "" {
		// A vCard needs a formatted name: the organisation or the first
		// address stands in.
		if v := card.Value(vcard.FieldOrganization); v != "" {
			full = strings.Split(v, ";")[0]
		} else if v := card.Value(vcard.FieldEmail); v != "" {
			full = v
		}
	}
	card.SetValue(vcard.FieldFormattedName, full)
	return ""
}
