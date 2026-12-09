package jmap

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"

	"github.com/ownlabs-dev/ownmail/internal/mail/davobj"
	"github.com/ownlabs-dev/ownmail/internal/mail/sched"
)

// Events as JSCalendar (RFC 8984, with the participants' calendarAddress
// of JMAP for Calendars), read from and written to the iCalendar objects of
// the calendars. The parts mapped are those people and programs use: the
// title, description, time and zone, duration, status, busy and privacy,
// priority, sequence, colour, keywords, locations and video calls, links,
// recurrence rules and changed or left out occurrences, the organiser and
// participants, and reminders.
//
// Writing changes only the iCalendar lines of the parts the program
// changed: every other line stays as it was (other programs' X- lines,
// attachments, the server's scheduling parameters on attendees, the time
// zone definitions), and so do the lines of parts it left alone, written
// as they were.

const (
	localLayout = "2006-01-02T15:04:05"
	utcLayout   = "2006-01-02T15:04:05Z"
	icalLocal   = "20060102T150405"
	icalUTC     = "20060102T150405Z"
	icalDate    = "20060102"
)

// zoneOf is how a DTSTART is written: a date, a floating time, a time in
// UTC or one in a zone.
type zoneOf struct {
	allDay, floating, utc bool
	tzid                  string
	loc                   *time.Location
	// name is the JSCalendar timeZone (nil: floating).
	name any
}

func readZone(cal *ical.Calendar, p *ical.Prop) (t time.Time, z zoneOf, ok bool) {
	if p == nil {
		return t, z, false
	}
	t, date, floating, err := davobj.ParseTime(cal, p)
	if err != nil {
		return t, z, false
	}
	switch {
	case date:
		z = zoneOf{allDay: true, loc: time.UTC}
	case floating:
		z = zoneOf{floating: true, loc: time.UTC}
	case strings.HasSuffix(strings.TrimSpace(p.Value), "Z"):
		z = zoneOf{utc: true, loc: time.UTC, name: "Etc/UTC"}
	default:
		tzid := p.Params.Get(ical.ParamTimezoneID)
		loc, exact := davobj.Zone(cal, tzid)
		if !exact {
			// A zone only approximated is given in UTC; written back
			// as it was unless the time changes.
			z = zoneOf{utc: true, loc: time.UTC, name: "Etc/UTC"}
		} else {
			z = zoneOf{tzid: tzid, loc: loc, name: zoneName(loc)}
		}
	}
	return t, z, true
}

func zoneName(loc *time.Location) string {
	if n := loc.String(); n != "UTC" && n != "" {
		return n
	}
	return "Etc/UTC"
}

// local writes t as a LocalDateTime in the zone.
func (z zoneOf) local(t time.Time) string {
	if z.allDay || z.floating {
		return t.Format(localLayout)
	}
	return t.In(z.loc).Format(localLayout)
}

// at reads a LocalDateTime of the zone.
func (z zoneOf) at(s string) (time.Time, bool) {
	t, err := time.ParseInLocation(localLayout, s, z.loc)
	return t, err == nil
}

// prop writes the LocalDateTime s as a property of the zone.
func (z zoneOf) prop(name, s string) (*ical.Prop, bool) {
	t, ok := z.at(s)
	if !ok {
		return nil, false
	}
	p := ical.NewProp(name)
	switch {
	case z.allDay:
		if t.Hour() != 0 || t.Minute() != 0 || t.Second() != 0 {
			return nil, false
		}
		p.Params.Set(ical.ParamValue, "DATE")
		p.Value = t.Format(icalDate)
	case z.floating:
		p.Value = t.Format(icalLocal)
	case z.utc:
		p.Value = t.UTC().Format(icalUTC)
	default:
		p.Params.Set(ical.ParamTimezoneID, z.tzid)
		p.Value = t.Format(icalLocal)
	}
	return p, true
}

// zoneFor is the zone of a JSCalendar start: timeZone (nil floating),
// showWithoutTime for a date.
func zoneFor(tz any, allDay bool) (zoneOf, bool) {
	if allDay {
		return zoneOf{allDay: true, loc: time.UTC}, true
	}
	switch name := tz.(type) {
	case nil:
		return zoneOf{floating: true, loc: time.UTC}, true
	case string:
		if name == "Etc/UTC" || name == "UTC" || name == "Etc/GMT" {
			return zoneOf{utc: true, loc: time.UTC, name: "Etc/UTC"}, true
		}
		loc, exact := davobj.Zone(ical.NewCalendar(), name)
		if !exact || loc.String() != name {
			return zoneOf{}, false
		}
		return zoneOf{tzid: name, loc: loc, name: name}, true
	}
	return zoneOf{}, false
}

// ---- durations ----

var durationRe = regexp.MustCompile(`^([+-]?)P(?:(\d+)W)?(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$`)

// parseDuration reads a (signed) Duration: days and the time of day apart.
func parseDuration(s string) (days int, clock time.Duration, ok bool) {
	m := durationRe.FindStringSubmatch(s)
	if m == nil || s == "P" || s == "PT" || strings.HasSuffix(s, "T") {
		return 0, 0, false
	}
	n := func(i int) int64 {
		v, _ := strconv.ParseInt(m[i], 10, 64)
		return v
	}
	if n(2) > 10000 || n(3) > 100000 || n(4) > 1000000 || n(5) > 10000000 || n(6) > 100000000 {
		return 0, 0, false
	}
	days = int(n(2)*7 + n(3))
	clock = time.Duration(n(4))*time.Hour + time.Duration(n(5))*time.Minute + time.Duration(n(6))*time.Second
	if m[1] == "-" {
		days, clock = -days, -clock
	}
	return days, clock, true
}

func formatDuration(days int, clock time.Duration) string {
	sign := ""
	if days < 0 || clock < 0 {
		sign, days, clock = "-", -days, -clock
	}
	if days > 0 && clock >= 24*time.Hour {
		days, clock = days+int(clock/(24*time.Hour)), clock%(24*time.Hour)
	}
	s := sign + "P"
	if days > 0 {
		s += strconv.Itoa(days) + "D"
	}
	if clock > 0 {
		s += "T"
		if h := clock / time.Hour; h > 0 {
			s += strconv.Itoa(int(h)) + "H"
		}
		if m := clock / time.Minute % 60; m > 0 {
			s += strconv.Itoa(int(m)) + "M"
		}
		if sec := clock / time.Second % 60; sec > 0 {
			s += strconv.Itoa(int(sec)) + "S"
		}
	}
	if days == 0 && clock == 0 {
		s += "T0S"
	}
	return s
}

// ---- recurrence rules ----

var ruleInts = map[string]string{"BYMONTHDAY": "byMonthDay", "BYYEARDAY": "byYearDay", "BYWEEKNO": "byWeekNo",
	"BYHOUR": "byHour", "BYMINUTE": "byMinute", "BYSECOND": "bySecond", "BYSETPOS": "bySetPosition"}

var weekdays = map[string]bool{"mo": true, "tu": true, "we": true, "th": true, "fr": true, "sa": true, "su": true}

func ruleToJS(v string, z zoneOf) map[string]any {
	r := map[string]any{"@type": "RecurrenceRule"}
	for _, part := range strings.Split(v, ";") {
		k, val, _ := strings.Cut(part, "=")
		k = strings.ToUpper(strings.TrimSpace(k))
		switch k {
		case "FREQ":
			r["frequency"] = strings.ToLower(val)
		case "INTERVAL", "COUNT":
			if n, err := strconv.Atoi(val); err == nil {
				r[strings.ToLower(k)] = n
			}
		case "RSCALE", "SKIP":
			r[strings.ToLower(k)] = strings.ToLower(val)
		case "WKST":
			r["firstDayOfWeek"] = strings.ToLower(val)
		case "BYDAY":
			var days []any
			for _, d := range strings.Split(val, ",") {
				d = strings.TrimSpace(d)
				if len(d) < 2 {
					continue
				}
				nd := map[string]any{"@type": "NDay", "day": strings.ToLower(d[len(d)-2:])}
				if n, err := strconv.Atoi(d[:len(d)-2]); err == nil && n != 0 {
					nd["nthOfPeriod"] = n
				}
				days = append(days, nd)
			}
			r["byDay"] = days
		case "BYMONTH":
			var months []any
			for _, m := range strings.Split(val, ",") {
				months = append(months, strings.TrimSpace(m))
			}
			r["byMonth"] = months
		case "UNTIL":
			p := ical.NewProp("UNTIL")
			p.Value = val
			if len(val) == len(icalDate) {
				p.Params.Set(ical.ParamValue, "DATE")
			}
			t, date, _, err := davobj.ParseTime(ical.NewCalendar(), p)
			if err == nil {
				if date || !strings.HasSuffix(val, "Z") {
					r["until"] = t.Format(localLayout)
				} else {
					r["until"] = z.local(t)
				}
			}
		default:
			if js, ok := ruleInts[k]; ok {
				var list []any
				for _, x := range strings.Split(val, ",") {
					if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
						list = append(list, n)
					}
				}
				r[js] = list
			}
		}
	}
	return r
}

var frequencies = map[string]bool{"yearly": true, "monthly": true, "weekly": true, "daily": true, "hourly": true, "minutely": true, "secondly": true}

// ruleFromJS writes a RecurrenceRule as an RRULE value.
func ruleFromJS(v any, z zoneOf) (string, bool) {
	r := obj(v)
	if r == nil {
		return "", false
	}
	freq := str(r["frequency"])
	if !frequencies[freq] {
		return "", false
	}
	parts := []string{"FREQ=" + strings.ToUpper(freq)}
	if s := str(r["rscale"]); s != "" {
		if s != "gregorian" {
			return "", false
		}
	}
	if n, ok := number(r["interval"]); ok {
		if n < 1 || n > 1000 {
			return "", false
		}
		if n > 1 {
			parts = append(parts, "INTERVAL="+strconv.Itoa(n))
		}
	}
	if d := str(r["firstDayOfWeek"]); d != "" {
		if !weekdays[d] {
			return "", false
		}
		parts = append(parts, "WKST="+strings.ToUpper(d))
	}
	if list, ok := r["byDay"].([]any); ok && len(list) > 0 {
		var days []string
		for _, x := range list {
			nd := obj(x)
			d := str(nd["day"])
			if !weekdays[d] {
				return "", false
			}
			s := strings.ToUpper(d)
			if n, ok := number(nd["nthOfPeriod"]); ok && n != 0 {
				if n < -53 || n > 53 {
					return "", false
				}
				s = strconv.Itoa(n) + s
			}
			days = append(days, s)
		}
		parts = append(parts, "BYDAY="+strings.Join(days, ","))
	}
	if list, ok := r["byMonth"].([]any); ok && len(list) > 0 {
		var months []string
		for _, x := range list {
			m := str(x)
			n, err := strconv.Atoi(strings.TrimSuffix(m, "L"))
			if err != nil || n < 1 || n > 12 {
				return "", false
			}
			months = append(months, m)
		}
		parts = append(parts, "BYMONTH="+strings.Join(months, ","))
	}
	keys := make([]string, 0, len(ruleInts))
	for k := range ruleInts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		list, ok := r[ruleInts[k]].([]any)
		if !ok || len(list) == 0 {
			continue
		}
		var vals []string
		for _, x := range list {
			n, ok := number(x)
			if !ok || n < -366 || n > 366 {
				return "", false
			}
			vals = append(vals, strconv.Itoa(n))
		}
		parts = append(parts, k+"="+strings.Join(vals, ","))
	}
	if n, ok := number(r["count"]); ok {
		if n < 1 {
			return "", false
		}
		parts = append(parts, "COUNT="+strconv.Itoa(n))
	}
	if u := str(r["until"]); u != "" {
		if _, ok := r["count"]; ok {
			return "", false
		}
		p, ok := z.prop("UNTIL", u)
		if !ok {
			return "", false
		}
		v := p.Value
		if !z.allDay && !z.floating {
			t, _ := z.at(u)
			v = t.UTC().Format(icalUTC)
		}
		parts = append(parts, "UNTIL="+v)
	}
	return strings.Join(parts, ";"), true
}

// ---- reading ----

// idOf is the id of an entry of a map in the JSCalendar object: the
// X-JMAP-ID it was written with, else one made from its content (so it
// stays the same between reads).
func idOf(p *ical.Prop, prefix, content string) string {
	if p != nil {
		if v := p.Params.Get("X-JMAP-ID"); v != "" && validID(v) {
			return v
		}
	}
	sum := sha256.Sum256([]byte(content))
	return prefix + hex.EncodeToString(sum[:5])
}

func text(p *ical.Prop) string {
	if p == nil {
		return ""
	}
	v, err := p.Text()
	if err != nil {
		return p.Value
	}
	return v
}

func lowerAddr(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 7 && strings.EqualFold(v[:7], "mailto:") {
		return "mailto:" + strings.ToLower(v[7:])
	}
	return v
}

var partStats = map[string]bool{"needs-action": true, "accepted": true, "declined": true, "tentative": true, "delegated": true}

func participantOf(p *ical.Prop, org bool) map[string]any {
	addr := lowerAddr(p.Value)
	out := map[string]any{"@type": "Participant", "calendarAddress": addr}
	if cn := p.Params.Get(ical.ParamCommonName); cn != "" {
		out["name"] = cn
	}
	if a := sched.Address(addr); a != "" {
		out["email"] = a
		out["sendTo"] = map[string]any{"imip": addr}
	}
	switch k := strings.ToLower(p.Params.Get(ical.ParamCalendarUserType)); k {
	case "individual", "group", "resource", "unknown":
		out["kind"] = k
	case "room":
		out["kind"] = "location"
	}
	if sb := p.Params.Get(ical.ParamSentBy); sb != "" {
		out["sentBy"] = sched.Address(sb)
	}
	if org {
		out["roles"] = map[string]any{"owner": true}
		return out
	}
	roles := map[string]any{"attendee": true}
	switch strings.ToUpper(p.Params.Get(ical.ParamRole)) {
	case "CHAIR":
		roles["chair"] = true
	case "OPT-PARTICIPANT":
		roles["optional"] = true
	case "NON-PARTICIPANT":
		roles = map[string]any{"informational": true}
	}
	out["roles"] = roles
	ps := strings.ToLower(p.Params.Get(ical.ParamParticipationStatus))
	if !partStats[ps] {
		ps = "needs-action"
	}
	out["participationStatus"] = ps
	if strings.EqualFold(p.Params.Get(ical.ParamRSVP), "TRUE") {
		out["expectReply"] = true
	}
	if sa := strings.ToLower(p.Params.Get("SCHEDULE-AGENT")); sa == "client" || sa == "none" {
		out["scheduleAgent"] = sa
	}
	if ss := p.Params.Get("SCHEDULE-STATUS"); ss != "" {
		var list []any
		for _, s := range strings.Split(ss, ",") {
			list = append(list, strings.TrimSpace(s))
		}
		out["scheduleStatus"] = list
	}
	return out
}

func alertOf(c *ical.Component, i int) (string, map[string]any) {
	a := map[string]any{"@type": "Alert"}
	trig := c.Props.Get(ical.PropTrigger)
	if trig == nil {
		return "", nil
	}
	if strings.EqualFold(trig.Params.Get(ical.ParamValue), "DATE-TIME") {
		t, err := time.Parse(icalUTC, strings.TrimSpace(trig.Value))
		if err != nil {
			return "", nil
		}
		a["trigger"] = map[string]any{"@type": "AbsoluteTrigger", "when": t.Format(utcLayout)}
	} else {
		v := strings.TrimSpace(trig.Value)
		days, clock, ok := parseDuration(v)
		if !ok {
			return "", nil
		}
		t := map[string]any{"@type": "OffsetTrigger", "offset": formatDuration(days, clock)}
		if strings.EqualFold(trig.Params.Get(ical.ParamRelated), "END") {
			t["relativeTo"] = "end"
		}
		a["trigger"] = t
	}
	if strings.EqualFold(c.Props.Get(ical.PropAction).Value, "EMAIL") {
		a["action"] = "email"
	}
	if p := c.Props.Get("ACKNOWLEDGED"); p != nil {
		if t, err := time.Parse(icalUTC, strings.TrimSpace(p.Value)); err == nil {
			a["acknowledged"] = t.Format(utcLayout)
		}
	}
	id := ""
	for _, name := range []string{ical.PropUID, "X-WR-ALARMUID"} {
		if p := c.Props.Get(name); p != nil && validID(p.Value) {
			id = p.Value
			break
		}
	}
	if id == "" {
		id = "a" + strconv.Itoa(i+1)
	}
	return id, a
}

// componentJS is the JSCalendar Event of one VEVENT of cal (a master or an
// override), without its recurrence.
func componentJS(cal *ical.Calendar, c *ical.Component) (map[string]any, zoneOf) {
	js := map[string]any{"@type": "Event"}
	if p := c.Props.Get(ical.PropUID); p != nil {
		js["uid"] = p.Value
	}
	start, z, ok := readZone(cal, c.Props.Get(ical.PropDateTimeStart))
	if ok {
		js["start"] = z.local(start)
		js["timeZone"] = z.name
		if z.allDay {
			js["showWithoutTime"] = true
		}
		dur := ""
		if p := c.Props.Get(ical.PropDuration); p != nil {
			if days, clock, ok := parseDuration(strings.TrimSpace(p.Value)); ok && days >= 0 && clock >= 0 {
				dur = formatDuration(days, clock)
			}
		} else if end, _, ok := readZone(cal, c.Props.Get(ical.PropDateTimeEnd)); ok && !end.Before(start) {
			if z.allDay {
				dur = formatDuration(int(end.Sub(start).Hours()/24), 0)
			} else {
				d := end.Sub(start)
				dur = formatDuration(int(d/(24*time.Hour)), d%(24*time.Hour))
			}
		} else if z.allDay {
			dur = "P1D"
		}
		if dur != "" && dur != "PT0S" {
			js["duration"] = dur
		}
	}
	if p := c.Props.Get(ical.PropSummary); p != nil {
		js["title"] = text(p)
	}
	if p := c.Props.Get(ical.PropDescription); p != nil {
		js["description"] = text(p)
	}
	switch strings.ToUpper(propValue(c, ical.PropStatus)) {
	case "TENTATIVE":
		js["status"] = "tentative"
	case "CANCELLED":
		js["status"] = "cancelled"
	case "CONFIRMED":
		js["status"] = "confirmed"
	}
	if strings.EqualFold(propValue(c, ical.PropTransparency), "TRANSPARENT") {
		js["freeBusyStatus"] = "free"
	}
	switch strings.ToUpper(propValue(c, ical.PropClass)) {
	case "PRIVATE":
		js["privacy"] = "private"
	case "CONFIDENTIAL":
		js["privacy"] = "secret"
	}
	if n, err := strconv.Atoi(propValue(c, ical.PropPriority)); err == nil && n > 0 && n <= 9 {
		js["priority"] = n
	}
	if n, err := strconv.Atoi(propValue(c, ical.PropSequence)); err == nil && n > 0 {
		js["sequence"] = n
	}
	if v := propValue(c, ical.PropColor); v != "" {
		js["color"] = v
	}
	if p := c.Props.Get(ical.PropCreated); p != nil {
		if t, err := time.Parse(icalUTC, strings.TrimSpace(p.Value)); err == nil {
			js["created"] = t.Format(utcLayout)
		}
	}
	for _, name := range []string{ical.PropLastModified, ical.PropDateTimeStamp} {
		if p := c.Props.Get(name); p != nil {
			if t, err := time.Parse(icalUTC, strings.TrimSpace(p.Value)); err == nil {
				js["updated"] = t.Format(utcLayout)
				break
			}
		}
	}
	kw := map[string]any{}
	for _, p := range c.Props.Values(ical.PropCategories) {
		list, err := p.TextList()
		if err != nil {
			continue
		}
		for _, k := range list {
			if k = strings.TrimSpace(k); k != "" {
				kw[k] = true
			}
		}
	}
	if len(kw) > 0 {
		js["keywords"] = kw
	}
	if p := c.Props.Get(ical.PropLocation); p != nil && text(p) != "" {
		js["locations"] = map[string]any{idOf(p, "l", text(p)): map[string]any{"@type": "Location", "name": text(p)}}
	}
	if list := c.Props.Values(ical.PropConference); len(list) > 0 {
		vl := map[string]any{}
		for _, p := range list {
			v := map[string]any{"@type": "VirtualLocation", "uri": p.Value}
			if l := p.Params.Get("LABEL"); l != "" {
				v["name"] = l
			}
			vl[idOf(&p, "v", p.Value)] = v
		}
		js["virtualLocations"] = vl
	}
	if list := c.Props.Values(ical.PropURL); len(list) > 0 {
		links := map[string]any{}
		for _, p := range list {
			links[idOf(&p, "k", p.Value)] = map[string]any{"@type": "Link", "href": p.Value}
		}
		js["links"] = links
	}
	parts := map[string]any{}
	keys := map[string]string{}
	if p := c.Props.Get(ical.PropOrganizer); p != nil {
		addr := lowerAddr(p.Value)
		js["organizerCalendarAddress"] = addr
		js["replyTo"] = map[string]any{"imip": addr}
		k := idOf(p, "p", addr)
		keys[addr] = k
		parts[k] = participantOf(p, true)
	}
	for _, p := range c.Props.Values(ical.PropAttendee) {
		addr := lowerAddr(p.Value)
		part := participantOf(&p, false)
		if k, ok := keys[addr]; ok {
			// The organiser is an attendee too.
			ex := obj(parts[k])
			for r := range obj(part["roles"]) {
				obj(ex["roles"])[r] = true
			}
			for f, v := range part {
				if _, has := ex[f]; !has {
					ex[f] = v
				}
			}
			continue
		}
		k := idOf(&p, "p", addr)
		keys[addr] = k
		parts[k] = part
	}
	if len(parts) > 0 {
		js["participants"] = parts
	}
	alerts := map[string]any{}
	n := 0
	for _, a := range c.Children {
		if a.Name != ical.CompAlarm {
			continue
		}
		if id, al := alertOf(a, n); al != nil {
			alerts[id] = al
		}
		n++
	}
	if len(alerts) > 0 {
		js["alerts"] = alerts
	}
	return js, z
}

func propValue(c *ical.Component, name string) string {
	if p := c.Props.Get(name); p != nil {
		return strings.TrimSpace(p.Value)
	}
	return ""
}

// events are the VEVENTs of cal: the master (nil when there is none) and
// the overrides.
func events(cal *ical.Calendar) (master *ical.Component, overrides []*ical.Component) {
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent {
			continue
		}
		if c.Props.Get(ical.PropRecurrenceID) != nil {
			overrides = append(overrides, c)
		} else if master == nil {
			master = c
		}
	}
	return master, overrides
}

// eventJS is the JSCalendar Event of a calendar object: its master with the
// recurrence rules and overrides (as patches of the master).
func eventJS(cal *ical.Calendar) (map[string]any, bool) {
	master, overrides := events(cal)
	if master == nil {
		if len(overrides) == 0 {
			return nil, false
		}
		// Only occurrences of a series (an invitation to some of them):
		// the first stands for the event.
		master = overrides[0]
		overrides = overrides[1:]
	}
	js, z := componentJS(cal, master)
	var rules []any
	for _, p := range master.Props.Values(ical.PropRecurrenceRule) {
		rules = append(rules, ruleToJS(p.Value, z))
	}
	if len(rules) > 0 {
		js["recurrenceRules"] = rules
	}
	if master.Props.Get(ical.PropRecurrenceID) != nil {
		if t, _, ok := readZone(cal, master.Props.Get(ical.PropRecurrenceID)); ok {
			js["recurrenceId"] = z.local(t)
		}
	}
	ov := map[string]any{}
	for _, p := range master.Props.Values(ical.PropRecurrenceDates) {
		for _, t := range davobj.ParseTimes(cal, &p) {
			ov[z.local(t)] = map[string]any{}
		}
	}
	for _, p := range master.Props.Values(ical.PropExceptionDates) {
		for _, t := range davobj.ParseTimes(cal, &p) {
			ov[z.local(t)] = map[string]any{"excluded": true}
		}
	}
	base := norm(js)
	for _, o := range overrides {
		t, _, ok := readZone(cal, o.Props.Get(ical.PropRecurrenceID))
		if !ok {
			continue
		}
		oj, _ := componentJS(cal, o)
		ov[z.local(t)] = diffPatch(base, norm(oj))
	}
	if len(ov) > 0 {
		js["recurrenceOverrides"] = ov
	}
	return js, true
}

// notInOverride are the properties a patch of an occurrence never has.
var notInOverride = map[string]bool{"@type": true, "uid": true, "recurrenceRules": true, "recurrenceOverrides": true,
	"excludedRecurrenceRules": true, "recurrenceId": true, "recurrenceIdTimeZone": true, "created": true, "updated": true,
	"relatedTo": true, "prodId": true, "method": true, "replyTo": true}

// diffPatch is the patch that makes base into o (top-level properties).
func diffPatch(base, o map[string]any) map[string]any {
	p := map[string]any{}
	for k, v := range o {
		if notInOverride[k] {
			continue
		}
		if !reflect.DeepEqual(base[k], v) {
			p[k] = v
		}
	}
	for k := range base {
		if _, ok := o[k]; !ok && !notInOverride[k] {
			p[k] = nil
		}
	}
	return p
}

// norm makes a value look as if read from JSON (numbers float64).
func norm(v map[string]any) map[string]any {
	b, _ := json.Marshal(v)
	var out map[string]any
	json.Unmarshal(b, &out)
	if out == nil {
		out = map[string]any{}
	}
	return out
}

func deepCopy(v map[string]any) map[string]any { return norm(v) }

// ---- writing ----

// The properties of an Event this mapping writes or ignores knowingly;
// others are refused (so nothing a program writes is lost silently).
var eventWritable = map[string]bool{"@type": true, "uid": true, "title": true, "description": true, "descriptionContentType": true,
	"start": true, "timeZone": true, "showWithoutTime": true, "duration": true, "status": true, "freeBusyStatus": true,
	"privacy": true, "priority": true, "sequence": true, "color": true, "keywords": true, "locations": true,
	"virtualLocations": true, "links": true, "recurrenceRules": true, "recurrenceOverrides": true, "participants": true,
	"organizerCalendarAddress": true, "replyTo": true, "alerts": true, "created": true, "updated": true, "prodId": true,
	"recurrenceId": true, "recurrenceIdTimeZone": true, "excluded": true, "timeZones": true, "locale": true}

// The groups of JSCalendar properties and the iCalendar lines they own.
var groups = []struct {
	keys  []string
	props []string
}{
	{[]string{"title"}, []string{ical.PropSummary}},
	{[]string{"description"}, []string{ical.PropDescription}},
	{[]string{"start", "timeZone", "showWithoutTime", "duration"}, []string{ical.PropDateTimeStart, ical.PropDateTimeEnd, ical.PropDuration}},
	{[]string{"status"}, []string{ical.PropStatus}},
	{[]string{"freeBusyStatus"}, []string{ical.PropTransparency}},
	{[]string{"privacy"}, []string{ical.PropClass}},
	{[]string{"priority"}, []string{ical.PropPriority}},
	{[]string{"sequence"}, []string{ical.PropSequence}},
	{[]string{"color"}, []string{ical.PropColor}},
	{[]string{"keywords"}, []string{ical.PropCategories}},
	{[]string{"locations"}, []string{ical.PropLocation}},
	{[]string{"virtualLocations"}, []string{ical.PropConference}},
	{[]string{"links"}, []string{ical.PropURL}},
	{[]string{"participants", "organizerCalendarAddress", "replyTo"}, []string{ical.PropOrganizer, ical.PropAttendee}},
	{[]string{"alerts"}, nil},
}

func changed(old, cur map[string]any, keys []string) bool {
	for _, k := range keys {
		if !reflect.DeepEqual(old[k], cur[k]) {
			return true
		}
	}
	return false
}

var colorRe = regexp.MustCompile(`^(#[0-9A-Fa-f]{6}([0-9A-Fa-f]{2})?|#[0-9A-Fa-f]{3}|[a-zA-Z]{3,30})$`)

func setText(c *ical.Component, name, v string) {
	p := ical.NewProp(name)
	p.SetText(v)
	c.Props.Set(p)
}

func setValue(c *ical.Component, name, v string) {
	p := ical.NewProp(name)
	p.Value = v
	c.Props.Set(p)
}

func oneLineText(s string, max int) bool {
	return len(s) <= max && !strings.ContainsAny(s, "\r\n\x00")
}

// writeComponent writes the parts of cur that differ from old into c (old
// as read from c; empty for a new component). zones collects the zones
// used. It returns a description of what is not valid.
func writeComponent(c *ical.Component, old, cur map[string]any, now time.Time, zones map[string]*time.Location) string {
	for k := range cur {
		if !eventWritable[k] {
			return "the property " + cut(k, 50) + " can't be stored"
		}
	}
	if t, ok := cur["@type"]; ok && t != "Event" {
		return "@type must be Event"
	}
	if ct, ok := cur["descriptionContentType"]; ok && ct != "text/plain" {
		return "descriptionContentType must be text/plain"
	}
	if cur["method"] != nil {
		return "method can't be set"
	}
	for _, g := range groups {
		if !changed(old, cur, g.keys) {
			continue
		}
		if g.keys[0] != "alerts" && g.keys[0] != "start" && g.keys[0] != "participants" {
			for _, p := range g.props {
				c.Props.Del(p)
			}
		}
		switch g.keys[0] {
		case "title", "description":
			v, ok := cur[g.keys[0]].(string)
			if cur[g.keys[0]] != nil && !ok || len(v) > 1<<20 || strings.ContainsRune(v, 0) {
				return g.keys[0] + " must be text"
			}
			if v != "" {
				setText(c, g.props[0], v)
			}
		case "start":
			if msg := writeTime(c, cur, zones); msg != "" {
				return msg
			}
		case "status":
			switch v := cur["status"]; v {
			case nil:
			case "confirmed", "tentative", "cancelled":
				setValue(c, ical.PropStatus, strings.ToUpper(v.(string)))
			default:
				return "status is not known"
			}
		case "freeBusyStatus":
			switch v := cur["freeBusyStatus"]; v {
			case nil, "busy":
			case "free":
				setValue(c, ical.PropTransparency, "TRANSPARENT")
			default:
				return "freeBusyStatus is not known"
			}
		case "privacy":
			switch v := cur["privacy"]; v {
			case nil, "public":
			case "private":
				setValue(c, ical.PropClass, "PRIVATE")
			case "secret":
				setValue(c, ical.PropClass, "CONFIDENTIAL")
			default:
				return "privacy is not known"
			}
		case "priority", "sequence":
			if v := cur[g.keys[0]]; v != nil {
				n, ok := number(v)
				if !ok || n < 0 || g.keys[0] == "priority" && n > 9 || n > 1<<30 {
					return g.keys[0] + " must be a number"
				}
				if n > 0 {
					setValue(c, g.props[0], strconv.Itoa(n))
				}
			}
		case "color":
			if v := cur["color"]; v != nil {
				s, ok := v.(string)
				if !ok || !colorRe.MatchString(s) {
					return "color must be a colour"
				}
				setValue(c, ical.PropColor, s)
			}
		case "keywords":
			var list []string
			for k, on := range obj(cur["keywords"]) {
				if on != true || !oneLineText(k, 255) {
					return "keywords must be words set to true"
				}
				list = append(list, k)
			}
			if len(list) > 0 {
				sort.Strings(list)
				p := ical.NewProp(ical.PropCategories)
				p.SetTextList(list)
				c.Props.Set(p)
			}
		case "locations":
			var names []string
			locs := obj(cur["locations"])
			for _, k := range sortedKeys(locs) {
				if n := strings.TrimSpace(str(obj(locs[k])["name"])); n != "" {
					names = append(names, n)
				}
			}
			if len(names) > 0 {
				v := strings.Join(names, "; ")
				if len(v) > 4096 || strings.ContainsRune(v, 0) {
					return "locations/name is too long"
				}
				p := ical.NewProp(ical.PropLocation)
				p.SetText(v)
				if len(locs) == 1 {
					for k := range locs {
						if validID(k) {
							p.Params.Set("X-JMAP-ID", k)
						}
					}
				}
				c.Props.Set(p)
			}
		case "virtualLocations":
			vl := obj(cur["virtualLocations"])
			for _, k := range sortedKeys(vl) {
				v := obj(vl[k])
				u := strings.TrimSpace(str(v["uri"]))
				if u == "" || !oneLineText(u, 2048) || strings.Contains(u, " ") {
					return "virtualLocations/" + cut(k, 50) + "/uri is not valid"
				}
				p := ical.NewProp(ical.PropConference)
				p.Params.Set(ical.ParamValue, "URI")
				if n := str(v["name"]); n != "" && oneLineText(n, 255) && !strings.ContainsAny(n, "\";:,") {
					p.Params.Set("LABEL", n)
				}
				if validID(k) {
					p.Params.Set("X-JMAP-ID", k)
				}
				p.Value = u
				c.Props.Add(p)
			}
		case "links":
			links := obj(cur["links"])
			for _, k := range sortedKeys(links) {
				u := strings.TrimSpace(str(obj(links[k])["href"]))
				if u == "" || !oneLineText(u, 2048) || strings.Contains(u, " ") {
					return "links/" + cut(k, 50) + "/href is not valid"
				}
				p := ical.NewProp(ical.PropURL)
				p.Params.Set(ical.ParamValue, "URI")
				if validID(k) {
					p.Params.Set("X-JMAP-ID", k)
				}
				p.Value = u
				c.Props.Add(p)
			}
		case "participants":
			if msg := writeParticipants(c, old, cur); msg != "" {
				return msg
			}
		case "alerts":
			if msg := writeAlerts(c, cur); msg != "" {
				return msg
			}
		}
	}
	stamp := now.UTC().Format(icalUTC)
	setValue(c, ical.PropDateTimeStamp, stamp)
	setValue(c, ical.PropLastModified, stamp)
	if c.Props.Get(ical.PropCreated) == nil {
		setValue(c, ical.PropCreated, stamp)
	}
	return ""
}

// writeTime writes DTSTART and DTEND of cur.
func writeTime(c *ical.Component, cur map[string]any, zones map[string]*time.Location) string {
	c.Props.Del(ical.PropDateTimeStart)
	c.Props.Del(ical.PropDateTimeEnd)
	c.Props.Del(ical.PropDuration)
	start := str(cur["start"])
	if start == "" {
		return "start is required"
	}
	allDay := cur["showWithoutTime"] == true
	z, ok := zoneFor(cur["timeZone"], allDay)
	if !ok {
		return "timeZone is not a known time zone"
	}
	p, ok := z.prop(ical.PropDateTimeStart, start)
	if !ok {
		return "start is not a date and time" + map[bool]string{true: " at midnight", false: ""}[allDay]
	}
	c.Props.Set(p)
	if z.tzid != "" {
		zones[z.tzid] = z.loc
	}
	days, clock := 0, time.Duration(0)
	if allDay {
		days = 1
	}
	if d, ok := cur["duration"]; ok && d != nil {
		s, _ := d.(string)
		var ok bool
		if days, clock, ok = parseDuration(s); !ok || days < 0 || clock < 0 || strings.HasPrefix(s, "+") {
			return "duration is not a duration"
		}
		if allDay && clock != 0 {
			return "an event without time lasts whole days"
		}
	}
	t, _ := z.at(start)
	end := t.AddDate(0, 0, days).Add(clock)
	if z.allDay && days == 1 {
		// A one-day event: DTSTART alone says so.
		return ""
	}
	if days == 0 && clock == 0 {
		return ""
	}
	ep, _ := z.prop(ical.PropDateTimeEnd, end.Format(localLayout))
	if z.utc {
		ep.Value = end.UTC().Format(icalUTC)
	}
	c.Props.Set(ep)
	return ""
}

// address of a participant: its calendarAddress, or its sendTo imip.
func participantAddress(p map[string]any) string {
	if v := str(p["calendarAddress"]); v != "" {
		return lowerAddr(v)
	}
	if v := str(obj(p["sendTo"])["imip"]); v != "" {
		return lowerAddr(v)
	}
	if v := str(p["email"]); v != "" {
		return lowerAddr("mailto:" + v)
	}
	return ""
}

// writeParticipants writes ORGANIZER and ATTENDEE lines; the parameters
// the mapping doesn't know (those of the server's scheduling among them)
// stay on the lines of the same addresses.
func writeParticipants(c *ical.Component, old, cur map[string]any) string {
	before := map[string]ical.Params{}
	var orgBefore ical.Params
	orgAddrBefore := ""
	if p := c.Props.Get(ical.PropOrganizer); p != nil {
		orgBefore, orgAddrBefore = p.Params, lowerAddr(p.Value)
	}
	for _, p := range c.Props.Values(ical.PropAttendee) {
		before[lowerAddr(p.Value)] = p.Params
	}
	c.Props.Del(ical.PropOrganizer)
	c.Props.Del(ical.PropAttendee)

	parts := obj(cur["participants"])
	if cur["participants"] != nil && parts == nil {
		return "participants must be an object"
	}
	org := ""
	switch {
	case !reflect.DeepEqual(old["organizerCalendarAddress"], cur["organizerCalendarAddress"]):
		org = lowerAddr(str(cur["organizerCalendarAddress"]))
	case !reflect.DeepEqual(old["replyTo"], cur["replyTo"]):
		org = lowerAddr(str(obj(cur["replyTo"])["imip"]))
	default:
		org = lowerAddr(str(cur["organizerCalendarAddress"]))
	}
	if org == "" {
		for _, k := range sortedKeys(parts) {
			if obj(obj(parts[k])["roles"])["owner"] == true {
				org = participantAddress(obj(parts[k]))
				break
			}
		}
	}
	if org != "" && sched.Address(org) == "" {
		return "organizerCalendarAddress must be a mailto: address"
	}
	if org == "" && len(parts) > 0 {
		return "an event with participants needs organizerCalendarAddress"
	}
	if len(parts) > sched.MaxAttendees+1 {
		return "too many participants"
	}
	var orgPart map[string]any
	orgKey := ""
	seen := map[string]bool{}
	for _, k := range sortedKeys(parts) {
		p := obj(parts[k])
		if p == nil {
			return "participants/" + cut(k, 50) + " must be an object"
		}
		addr := participantAddress(p)
		if sched.Address(addr) == "" {
			return "participants/" + cut(k, 50) + "/calendarAddress must be a mailto: address"
		}
		if seen[addr] {
			return "participants/" + cut(k, 50) + " is there twice"
		}
		seen[addr] = true
		roles := obj(p["roles"])
		if addr == org {
			orgPart, orgKey = p, k
		}
		attendee := roles == nil || roles["attendee"] == true || roles["chair"] == true || roles["optional"] == true || roles["informational"] == true
		if addr == org && !attendee {
			continue
		}
		prop := ical.NewProp(ical.PropAttendee)
		prop.Value = addr
		for name, vals := range before[addr] {
			prop.Params[name] = append([]string{}, vals...)
		}
		if msg := participantParams(prop, p, k); msg != "" {
			return msg
		}
		role := "REQ-PARTICIPANT"
		switch {
		case roles["chair"] == true:
			role = "CHAIR"
		case roles["optional"] == true:
			role = "OPT-PARTICIPANT"
		case roles["informational"] == true && roles["attendee"] != true:
			role = "NON-PARTICIPANT"
		}
		prop.Params.Set(ical.ParamRole, role)
		ps := str(p["participationStatus"])
		if ps == "" {
			ps = "needs-action"
		}
		if !partStats[ps] {
			return "participants/" + cut(k, 50) + "/participationStatus is not known"
		}
		prop.Params.Set(ical.ParamParticipationStatus, strings.ToUpper(ps))
		if p["expectReply"] == true {
			prop.Params.Set(ical.ParamRSVP, "TRUE")
		} else {
			prop.Params.Del(ical.ParamRSVP)
		}
		switch sa := str(p["scheduleAgent"]); sa {
		case "", "server":
			prop.Params.Del("SCHEDULE-AGENT")
		case "client", "none":
			prop.Params.Set("SCHEDULE-AGENT", strings.ToUpper(sa))
		default:
			return "participants/" + cut(k, 50) + "/scheduleAgent is not known"
		}
		c.Props.Add(prop)
	}
	if org != "" {
		prop := ical.NewProp(ical.PropOrganizer)
		prop.Value = org
		if org == orgAddrBefore {
			for name, vals := range orgBefore {
				prop.Params[name] = append([]string{}, vals...)
			}
		}
		if orgPart != nil {
			if msg := participantParams(prop, orgPart, orgKey); msg != "" {
				return msg
			}
		}
		c.Props.Set(prop)
	}
	return ""
}

var cuTypes = map[string]string{"individual": "INDIVIDUAL", "group": "GROUP", "resource": "RESOURCE", "location": "ROOM", "unknown": "UNKNOWN"}

// participantParams sets the name, kind and id of a participant's line.
func participantParams(prop *ical.Prop, p map[string]any, key string) string {
	if n := str(p["name"]); n != "" {
		if !oneLineText(n, 255) || strings.ContainsAny(n, "\"") {
			return "participants/" + cut(key, 50) + "/name is not valid"
		}
		prop.Params.Set(ical.ParamCommonName, n)
	} else {
		prop.Params.Del(ical.ParamCommonName)
	}
	if k := str(p["kind"]); k != "" {
		t, ok := cuTypes[k]
		if !ok {
			return "participants/" + cut(key, 50) + "/kind is not known"
		}
		prop.Params.Set(ical.ParamCalendarUserType, t)
	}
	if validID(key) {
		prop.Params.Set("X-JMAP-ID", key)
	}
	return ""
}

// writeAlerts writes VALARMs; an alert keeps the other lines of the VALARM
// it was read from.
func writeAlerts(c *ical.Component, cur map[string]any) string {
	before := map[string]*ical.Component{}
	var kept []*ical.Component
	n := 0
	for _, a := range c.Children {
		if a.Name != ical.CompAlarm {
			kept = append(kept, a)
			continue
		}
		if id, al := alertOf(a, n); al != nil {
			before[id] = a
		}
		n++
	}
	alerts := obj(cur["alerts"])
	if len(alerts) > 20 {
		return "too many alerts"
	}
	title := text(c.Props.Get(ical.PropSummary))
	if title == "" {
		title = "Reminder"
	}
	for _, k := range sortedKeys(alerts) {
		a := obj(alerts[k])
		trig := obj(a["trigger"])
		alarm := before[k]
		if alarm == nil {
			alarm = ical.NewComponent(ical.CompAlarm)
			if validID(k) {
				setValue(alarm, ical.PropUID, k)
			}
		}
		p := ical.NewProp(ical.PropTrigger)
		switch str(trig["@type"]) {
		case "OffsetTrigger", "":
			days, clock, ok := parseDuration(str(trig["offset"]))
			if !ok {
				return "alerts/" + cut(k, 50) + "/trigger/offset is not a duration"
			}
			p.Value = formatDuration(days, clock)
			switch str(trig["relativeTo"]) {
			case "", "start":
			case "end":
				p.Params.Set(ical.ParamRelated, "END")
			default:
				return "alerts/" + cut(k, 50) + "/trigger/relativeTo is not known"
			}
		case "AbsoluteTrigger":
			t, err := time.Parse(utcLayout, str(trig["when"]))
			if err != nil {
				return "alerts/" + cut(k, 50) + "/trigger/when is not a time in UTC"
			}
			p.Params.Set(ical.ParamValue, "DATE-TIME")
			p.Value = t.UTC().Format(icalUTC)
		default:
			return "alerts/" + cut(k, 50) + "/trigger is not known"
		}
		alarm.Props.Set(p)
		action := "DISPLAY"
		switch str(a["action"]) {
		case "", "display":
		case "email":
			action = "EMAIL"
		default:
			return "alerts/" + cut(k, 50) + "/action is not known"
		}
		setValue(alarm, ical.PropAction, action)
		if alarm.Props.Get(ical.PropDescription) == nil {
			setText(alarm, ical.PropDescription, title)
		}
		if action == "EMAIL" && alarm.Props.Get(ical.PropSummary) == nil {
			setText(alarm, ical.PropSummary, title)
		}
		if ack := str(a["acknowledged"]); ack != "" {
			if t, err := time.Parse(utcLayout, ack); err == nil {
				setValue(alarm, "ACKNOWLEDGED", t.UTC().Format(icalUTC))
			}
		} else {
			alarm.Props.Del("ACKNOWLEDGED")
		}
		kept = append(kept, alarm)
	}
	c.Children = kept
	return ""
}

// applyValues applies a patch of decoded values (RFC 8984 PatchObject:
// paths of properties, null removes); it returns the path that can't be
// applied, or "".
func applyValues(target map[string]any, patch map[string]any) string {
	raw := map[string]json.RawMessage{}
	for k, v := range patch {
		b, err := json.Marshal(v)
		if err != nil {
			return k
		}
		raw[k] = b
	}
	return applyPatch(target, raw)
}

// writeEvent writes the JSCalendar Event cur into cal (old: the Event as
// read from cal; empty for a new one). It returns a description of what is
// not valid.
func writeEvent(cal *ical.Calendar, old, cur map[string]any, now time.Time) string {
	old, cur = norm(old), norm(cur)
	master, overrides := events(cal)
	if master == nil {
		if len(overrides) > 0 {
			master = overrides[0]
			overrides = overrides[1:]
		} else {
			master = ical.NewComponent(ical.CompEvent)
			setValue(master, ical.PropUID, str(cur["uid"]))
			cal.Children = append(cal.Children, master)
		}
	}
	zones := map[string]*time.Location{}
	oldMaster := map[string]any{}
	for k, v := range old {
		if k != "recurrenceRules" && k != "recurrenceOverrides" {
			oldMaster[k] = v
		}
	}
	curMaster := map[string]any{}
	for k, v := range cur {
		if k != "recurrenceRules" && k != "recurrenceOverrides" {
			curMaster[k] = v
		}
	}
	if msg := writeComponent(master, oldMaster, curMaster, now, zones); msg != "" {
		return msg
	}
	_, z, ok := readZone(cal, master.Props.Get(ical.PropDateTimeStart))
	if !ok {
		return "start is required"
	}
	if changed(old, cur, []string{"recurrenceRules", "start", "timeZone", "showWithoutTime"}) {
		master.Props.Del(ical.PropRecurrenceRule)
		rules, _ := cur["recurrenceRules"].([]any)
		if cur["recurrenceRules"] != nil && rules == nil {
			return "recurrenceRules must be a list"
		}
		for _, r := range rules {
			v, ok := ruleFromJS(r, z)
			if !ok {
				return "recurrenceRules has a rule that is not valid"
			}
			p := ical.NewProp(ical.PropRecurrenceRule)
			p.Value = v
			master.Props.Add(p)
		}
	}
	if changed(old, cur, []string{"recurrenceOverrides", "start", "timeZone", "showWithoutTime"}) || changed(oldMaster, curMaster, keysOf(curMaster, oldMaster)) {
		if msg := writeOverrides(cal, master, overrides, z, old, cur, now, zones); msg != "" {
			return msg
		}
	}
	addZones(cal, zones, now)
	return ""
}

func keysOf(ms ...map[string]any) []string {
	var out []string
	for _, m := range ms {
		for k := range m {
			out = append(out, k)
		}
	}
	return out
}

// writeOverrides writes the occurrences of a series: EXDATE for those left
// out, RDATE for those added, and a VEVENT with RECURRENCE-ID for those
// changed; an occurrence changed before keeps the lines of its VEVENT.
func writeOverrides(cal *ical.Calendar, master *ical.Component, overrides []*ical.Component, z zoneOf, old, cur map[string]any,
	now time.Time, zones map[string]*time.Location) string {
	ov := obj(cur["recurrenceOverrides"])
	if cur["recurrenceOverrides"] != nil && ov == nil {
		return "recurrenceOverrides must be an object"
	}
	if len(ov) > 1000 {
		return "too many recurrenceOverrides"
	}
	oldZone := z
	if _, oz, ok := readZone(cal, master.Props.Get(ical.PropDateTimeStart)); ok {
		oldZone = oz
	}
	before := map[string]*ical.Component{}
	for _, o := range overrides {
		if t, _, ok := readZone(cal, o.Props.Get(ical.PropRecurrenceID)); ok {
			before[oldZone.local(t)] = o
		}
	}
	master.Props.Del(ical.PropExceptionDates)
	master.Props.Del(ical.PropRecurrenceDates)
	var kids []*ical.Component
	for _, c := range cal.Children {
		if c.Name == ical.CompEvent && c != master && c.Props.Get(ical.PropRecurrenceID) != nil {
			continue
		}
		kids = append(kids, c)
	}
	base := map[string]any{}
	for k, v := range cur {
		if !notInOverride[k] {
			base[k] = v
		}
	}
	base = norm(base)
	for _, key := range sortedPlain(ov) {
		patch := obj(ov[key])
		if patch == nil {
			return "recurrenceOverrides/" + cut(key, 50) + " must be an object"
		}
		at, ok := z.prop(ical.PropRecurrenceID, key)
		if !ok {
			return "recurrenceOverrides/" + cut(key, 50) + " is not an occurrence's start"
		}
		if patch["excluded"] == true {
			at.Name = ical.PropExceptionDates
			master.Props.Add(at)
			continue
		}
		if len(patch) == 0 {
			at.Name = ical.PropRecurrenceDates
			master.Props.Add(at)
			continue
		}
		for k := range patch {
			top, _, _ := strings.Cut(k, "/")
			if notInOverride[top] || !eventWritable[top] || top == "excluded" {
				return "recurrenceOverrides/" + cut(key, 50) + "/" + cut(k, 50) + " can't be changed for one occurrence"
			}
		}
		inst := deepCopy(base)
		inst["start"] = key
		if bad := applyValues(inst, patch); bad != "" {
			return "recurrenceOverrides/" + cut(key, 50) + "/" + cut(bad, 50) + " can't be applied"
		}
		comp := before[key]
		var was map[string]any
		if comp != nil {
			oj, _ := componentJS(cal, comp)
			was = norm(oj)
		} else {
			comp = ical.NewComponent(ical.CompEvent)
			setValue(comp, ical.PropUID, propValue(master, ical.PropUID))
			was = map[string]any{}
		}
		comp.Props.Set(at)
		if comp.Props.Get(ical.PropSequence) == nil && master.Props.Get(ical.PropSequence) != nil {
			setValue(comp, ical.PropSequence, propValue(master, ical.PropSequence))
		}
		inst["uid"] = propValue(master, ical.PropUID)
		if msg := writeComponent(comp, was, inst, now, zones); msg != "" {
			return "recurrenceOverrides/" + cut(key, 50) + ": " + msg
		}
		kids = append(kids, comp)
	}
	cal.Children = kids
	return ""
}

// sortedPlain are the keys of a map in order.
func sortedPlain(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// addZones adds a VTIMEZONE for every zone used that cal doesn't define.
func addZones(cal *ical.Calendar, zones map[string]*time.Location, now time.Time) {
	have := map[string]bool{}
	for _, c := range cal.Children {
		if c.Name == ical.CompTimezone {
			have[propValue(c, ical.PropTimezoneID)] = true
		}
	}
	names := make([]string, 0, len(zones))
	for n := range zones {
		names = append(names, n)
	}
	sort.Strings(names)
	var add []*ical.Component
	for _, n := range names {
		if have[n] {
			continue
		}
		from := now.AddDate(-1, 0, 0)
		if master, _ := events(cal); master != nil {
			if t, _, ok := readZone(cal, master.Props.Get(ical.PropDateTimeStart)); ok && t.Before(from) {
				from = t
			}
		}
		add = append(add, davobj.Timezone(zones[n], from, now.AddDate(5, 0, 0)))
	}
	// Time zones come first, as programs write them.
	cal.Children = append(add, cal.Children...)
}

// newCalendar is an empty iCalendar object of this server.
func newCalendar() *ical.Calendar {
	cal := ical.NewCalendar()
	setValue(cal.Component, ical.PropVersion, "2.0")
	setValue(cal.Component, ical.PropProductID, "-//ownpanel//calendar//EN")
	return cal
}

// newEventUID is the UID of a new event.
func newEventUID() string {
	return strings.TrimSuffix(newCardUID(), "@ownmail")
}
