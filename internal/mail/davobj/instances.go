package davobj

import (
	"time"

	"github.com/emersion/go-ical"
)

// Instance is one occurrence of an event of a calendar object, for showing
// it (the calendar in the browser).
type Instance struct {
	// Comp is the component the occurrence comes from: the master of a
	// series or an override (RECURRENCE-ID).
	Comp *ical.Component
	// Start and End are in UTC; for all-day events, the start of the days
	// (floating dates read as UTC).
	Start, End time.Time
	AllDay     bool
	// Recurring: the occurrence belongs to a series (also an override).
	Recurring bool
	// RecurrenceID names the occurrence in the series ("" when the event
	// doesn't repeat): the occurrence's start, as an iCalendar UTC
	// date-time, or a date for all-day series.
	RecurrenceID string
}

func recurrenceID(t time.Time, allDay bool) string {
	if allDay {
		return t.UTC().Format("20060102")
	}
	return t.UTC().Format("20060102T150405Z")
}

// Instances returns the occurrences of the events of a calendar object
// that overlap [qs, qe), with series expanded as for busy times
// (MaxInstances occurrences, the index's horizon); overrides replace the
// occurrences they name. budget is spent per occurrence looked at; ok is
// false when it ran out (the list is then incomplete). Tasks, cancelled
// occurrences and rules that are not expanded are left out.
func Instances(cal *ical.Calendar, qs, qe time.Time, budget *int) (out []Instance, ok bool) {
	tz := newTZ(cal)
	overridden := map[int64]bool{}
	for _, c := range cal.Children {
		if c.Name != CompEvent {
			continue
		}
		if p := c.Props.Get(ical.PropRecurrenceID); p != nil {
			if t, _, _, err := tz.parse(p); err == nil {
				overridden[t.Unix()] = true
			}
		}
	}
	spend := func() bool {
		if *budget <= 0 {
			return false
		}
		*budget--
		return true
	}
	add := func(c *ical.Component, s, e time.Time, allDay, recurring bool, rid string) {
		if e.Equal(s) {
			e = s.Add(time.Minute)
		}
		if !s.Before(qe) || !e.After(qs) {
			return
		}
		out = append(out, Instance{Comp: c, Start: s.UTC(), End: e.UTC(), AllDay: allDay, Recurring: recurring, RecurrenceID: rid})
	}
	for _, c := range cal.Children {
		if c.Name != CompEvent {
			continue
		}
		allDay := false
		if p := c.Props.Get(ical.PropDateTimeStart); p != nil {
			if _, date, _, err := tz.parse(p); err == nil {
				allDay = date
			}
		}
		t, err := timingOf(c, tz)
		if err != nil || t.open || t.unexpanded {
			continue
		}
		if p := c.Props.Get(ical.PropRecurrenceID); p != nil {
			if !spend() {
				return out, false
			}
			rt, date, _, err := tz.parse(p)
			if err != nil {
				continue
			}
			add(c, t.start, t.end, allDay, true, recurrenceID(rt, date))
			continue
		}
		if t.recur == nil {
			if !spend() {
				return out, false
			}
			add(c, t.start, t.end, allDay, false, "")
			continue
		}
		next := t.recur.Iterator()
		for n := 0; n <= MaxInstances; n++ {
			v, more := next()
			if !more || !v.Before(qe) {
				break
			}
			if !spend() {
				return out, false
			}
			if overridden[v.Unix()] {
				continue
			}
			add(c, v, t.endOf(v), allDay, true, recurrenceID(v, allDay))
		}
	}
	return out, true
}
