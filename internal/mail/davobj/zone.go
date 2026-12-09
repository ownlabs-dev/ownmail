package davobj

import (
	"fmt"
	"strings"
	"time"

	"github.com/emersion/go-ical"
)

// Zone resolves a TZID of cal the way the index does (tz.go); exact is
// false when the result only approximates the zone (or is UTC for an
// unknown one).
func Zone(cal *ical.Calendar, tzid string) (loc *time.Location, exact bool) {
	loc, approx := newTZ(cal).location(tzid)
	return loc, !approx
}

// ParseTime reads a DATE or DATE-TIME property of cal: date is set for a
// date, floating for a date-time without zone. A time in a zone that is
// only approximated is read in that approximation.
func ParseTime(cal *ical.Calendar, p *ical.Prop) (t time.Time, date, floating bool, err error) {
	t, date, _, err = newTZ(cal).parse(p)
	if err != nil || date {
		return t, date, false, err
	}
	v := strings.TrimSpace(p.Value)
	floating = !strings.HasSuffix(v, "Z") && p.Params.Get(ical.ParamTimezoneID) == ""
	return t, date, floating, nil
}

// ParseTimes reads the dates of an RDATE or EXDATE property (a PERIOD by
// its start); values that cannot be read are left out.
func ParseTimes(cal *ical.Calendar, p *ical.Prop) []time.Time {
	return newTZ(cal).parseList(p)
}

// maxTransitions bounds the observances of one VTIMEZONE written without
// yearly rules.
const maxTransitions = 64

type transition struct {
	at       time.Time // in UTC
	from, to int       // offsets in seconds
	name     string
	dst      bool
}

// transitions lists the changes of loc's offset in [from, to), at most
// limit of them.
func transitions(loc *time.Location, from, to time.Time, limit int) []transition {
	var out []transition
	t := from.In(loc)
	for len(out) < limit {
		_, end := t.ZoneBounds()
		if end.IsZero() || !end.Before(to) {
			break
		}
		_, before := end.Add(-time.Second).In(loc).Zone()
		name, after := end.In(loc).Zone()
		if before != after {
			out = append(out, transition{at: end.UTC(), from: before, to: after, name: name, dst: end.In(loc).IsDST()})
		}
		t = end.In(loc)
	}
	return out
}

// yearlyRule is the RRULE of a transition that happens every year on the
// same weekday of a month at the same local time: its pattern names it.
func yearlyRule(tr transition) (rule, pattern string) {
	local := tr.at.Add(time.Duration(tr.from) * time.Second)
	d := local.Day()
	days := time.Date(local.Year(), local.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	ord := (d-1)/7 + 1
	if d+7 > days {
		ord = -1
	}
	wd := strings.ToUpper(local.Weekday().String()[:2])
	rule = fmt.Sprintf("FREQ=YEARLY;BYMONTH=%d;BYDAY=%d%s", int(local.Month()), ord, wd)
	return rule, fmt.Sprintf("%s %s %d>%d", rule, local.Format("150405"), tr.from, tr.to)
}

func formatOffset(sec int) string {
	sign := "+"
	if sec < 0 {
		sign, sec = "-", -sec
	}
	s := fmt.Sprintf("%s%02d%02d", sign, sec/3600, sec/60%60)
	if sec%60 != 0 {
		s += fmt.Sprintf("%02d", sec%60)
	}
	return s
}

func observance(tr transition, rule string) *ical.Component {
	name := ical.CompTimezoneStandard
	if tr.dst {
		name = ical.CompTimezoneDaylight
	}
	c := ical.NewComponent(name)
	start := ical.NewProp(ical.PropDateTimeStart)
	start.Value = tr.at.Add(time.Duration(tr.from) * time.Second).Format(dateTimeFormat)
	c.Props.Set(start)
	for _, p := range [][2]string{{ical.PropTimezoneOffsetFrom, formatOffset(tr.from)}, {ical.PropTimezoneOffsetTo, formatOffset(tr.to)}} {
		prop := ical.NewProp(p[0])
		prop.Value = p[1]
		c.Props.Set(prop)
	}
	if tr.name != "" && !strings.HasPrefix(tr.name, "+") && !strings.HasPrefix(tr.name, "-") {
		prop := ical.NewProp(ical.PropTimezoneName)
		prop.SetText(tr.name)
		c.Props.Set(prop)
	}
	if rule != "" {
		prop := ical.NewProp(ical.PropRecurrenceRule)
		prop.Value = rule
		c.Props.Set(prop)
	}
	return c
}

// Timezone is a VTIMEZONE for the IANA zone loc, good for times from from
// on: two yearly rules when the zone changes on the same weekdays in the
// year of from and the two after it, else every change from a year before
// from until to (at most maxTransitions), or one observance for a zone
// without changes. Programs that know the zone by its name use their own
// data; the others get the offsets right.
func Timezone(loc *time.Location, from, to time.Time) *ical.Component {
	tz := ical.NewComponent(ical.CompTimezone)
	id := ical.NewProp(ical.PropTimezoneID)
	id.Value = loc.String()
	tz.Props.Set(id)
	y := from.Year()
	start := time.Date(y, 1, 1, 0, 0, 0, 0, loc)
	perYear := make([][]transition, 3)
	regular := true
	for i := range perYear {
		perYear[i] = transitions(loc, start.AddDate(i, 0, 0), start.AddDate(i+1, 0, 0), 4)
		if len(perYear[i]) != 2 {
			regular = false
		}
	}
	if regular {
		for k := 0; k < 2; k++ {
			_, p0 := yearlyRule(perYear[0][k])
			for i := 1; i < 3; i++ {
				if _, p := yearlyRule(perYear[i][k]); p != p0 {
					regular = false
				}
			}
		}
	}
	if regular {
		for _, tr := range perYear[0] {
			rule, _ := yearlyRule(tr)
			tz.Children = append(tz.Children, observance(tr, rule))
		}
		return tz
	}
	if !to.After(from) {
		to = from
	}
	list := transitions(loc, start.AddDate(-1, 0, 0), to.AddDate(1, 0, 0), maxTransitions)
	if len(list) == 0 {
		name, off := start.Zone()
		tz.Children = append(tz.Children, observance(transition{at: time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC).Add(-time.Duration(off) * time.Second),
			from: off, to: off, name: name}, ""))
		return tz
	}
	// The offset before the first change, from long before.
	first := list[0]
	tz.Children = append(tz.Children, observance(transition{at: time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC).Add(-time.Duration(first.from) * time.Second),
		from: first.from, to: first.from, name: ""}, ""))
	for _, tr := range list {
		tz.Children = append(tz.Children, observance(tr, ""))
	}
	return tz
}
