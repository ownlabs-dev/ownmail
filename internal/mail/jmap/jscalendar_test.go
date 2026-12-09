package jmap

import (
	"strings"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/davobj"
)

// An event as Outlook writes it: a zone of its own, a weekly series with
// an end, one occurrence left out and one moved, an organiser and an
// attendee, a reminder and a line of another program.
const outlookEvent = `BEGIN:VCALENDAR
VERSION:2.0
PRODID:-//Microsoft Corporation//Outlook 16.0 MIMEDIR//EN
BEGIN:VTIMEZONE
TZID:W. Europe Standard Time
BEGIN:STANDARD
DTSTART:16011028T030000
RRULE:FREQ=YEARLY;BYDAY=-1SU;BYMONTH=10
TZOFFSETFROM:+0200
TZOFFSETTO:+0100
END:STANDARD
BEGIN:DAYLIGHT
DTSTART:16010325T020000
RRULE:FREQ=YEARLY;BYDAY=-1SU;BYMONTH=3
TZOFFSETFROM:+0100
TZOFFSETTO:+0200
END:DAYLIGHT
END:VTIMEZONE
BEGIN:VEVENT
UID:weekly-1
DTSTAMP:20261201T080000Z
DTSTART;TZID=W. Europe Standard Time:20261207T100000
DTEND;TZID=W. Europe Standard Time:20261207T113000
RRULE:FREQ=WEEKLY;BYDAY=MO;UNTIL=20270201T090000Z
EXDATE;TZID=W. Europe Standard Time:20261228T100000
SUMMARY:Weekly planning
DESCRIPTION:Agenda\, then lunch
LOCATION:Room 4
ORGANIZER;CN=Alice:mailto:alice@example.org
ATTENDEE;CN=Bob;PARTSTAT=ACCEPTED;ROLE=REQ-PARTICIPANT;SCHEDULE-STATUS=2.0:mailto:bob@example.org
SEQUENCE:2
X-MICROSOFT-CDO-BUSYSTATUS:BUSY
BEGIN:VALARM
ACTION:DISPLAY
DESCRIPTION:Reminder
TRIGGER;RELATED=START:-PT15M
END:VALARM
END:VEVENT
BEGIN:VEVENT
UID:weekly-1
DTSTAMP:20261201T080000Z
RECURRENCE-ID;TZID=W. Europe Standard Time:20261214T100000
DTSTART;TZID=W. Europe Standard Time:20261214T140000
DTEND;TZID=W. Europe Standard Time:20261214T153000
SUMMARY:Weekly planning
LOCATION:Room 4
ORGANIZER;CN=Alice:mailto:alice@example.org
ATTENDEE;CN=Bob;PARTSTAT=ACCEPTED;ROLE=REQ-PARTICIPANT;SCHEDULE-STATUS=2.0:mailto:bob@example.org
SEQUENCE:2
END:VEVENT
END:VCALENDAR
`

func decodeEvent(t *testing.T, s string) map[string]any {
	t.Helper()
	cal, err := davobj.DecodeCalendar([]byte(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")))
	if err != nil {
		t.Fatal(err)
	}
	js, ok := eventJS(cal)
	if !ok {
		t.Fatal("no event")
	}
	return norm(js)
}

func TestEventToJSCalendar(t *testing.T) {
	js := decodeEvent(t, outlookEvent)
	for k, v := range map[string]any{"uid": "weekly-1", "title": "Weekly planning", "description": "Agenda, then lunch",
		"start": "2026-12-07T10:00:00", "timeZone": "Europe/Berlin", "duration": "PT1H30M", "sequence": float64(2),
		"organizerCalendarAddress": "mailto:alice@example.org"} {
		if !jsonEqual(js[k], v) {
			t.Errorf("%s = %v, want %v", k, js[k], v)
		}
	}
	rule := js["recurrenceRules"].([]any)[0].(map[string]any)
	if rule["frequency"] != "weekly" || rule["until"] != "2027-02-01T10:00:00" || obj(rule["byDay"].([]any)[0])["day"] != "mo" {
		t.Errorf("rule %v", rule)
	}
	ov := obj(js["recurrenceOverrides"])
	if obj(ov["2026-12-28T10:00:00"])["excluded"] != true {
		t.Errorf("left out occurrence: %v", ov)
	}
	// The moved occurrence: a later start, and no description and no
	// reminder of its own (Outlook didn't copy them).
	moved := obj(ov["2026-12-14T10:00:00"])
	if !jsonEqual(moved, map[string]any{"start": "2026-12-14T14:00:00", "description": nil, "alerts": nil}) {
		t.Errorf("moved occurrence: %v", moved)
	}
	var bob map[string]any
	for _, p := range obj(js["participants"]) {
		if obj(p)["calendarAddress"] == "mailto:bob@example.org" {
			bob = obj(p)
		}
	}
	if bob == nil || bob["participationStatus"] != "accepted" || bob["name"] != "Bob" || obj(bob["roles"])["attendee"] != true {
		t.Errorf("bob %v", bob)
	}
	alerts := obj(js["alerts"])
	if len(alerts) != 1 {
		t.Fatalf("alerts %v", alerts)
	}
	for _, a := range alerts {
		if obj(obj(a)["trigger"])["offset"] != "-PT15M" {
			t.Errorf("alert %v", a)
		}
	}
}

// Changing the title over JMAP changes that line only: the zone of
// Outlook, the series, the moved occurrence, the server's scheduling
// parameters and the other program's line stay.
func TestEventWriteKeepsTheRest(t *testing.T) {
	cal, err := davobj.DecodeCalendar([]byte(strings.ReplaceAll(outlookEvent, "\n", "\r\n")))
	if err != nil {
		t.Fatal(err)
	}
	old, _ := eventJS(cal)
	cur := deepCopy(old)
	cur["title"] = "Planning"
	if msg := writeEvent(cal, old, cur, time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)); msg != "" {
		t.Fatal(msg)
	}
	out := string(davobj.EncodeCalendar(cal))
	for _, want := range []string{"SUMMARY:Planning", "DTSTART;TZID=W. Europe Standard Time:20261207T100000",
		"RRULE:FREQ=WEEKLY;BYDAY=MO;UNTIL=20270201T090000Z", "X-MICROSOFT-CDO-BUSYSTATUS:BUSY", "SCHEDULE-STATUS=2.0",
		"RECURRENCE-ID;TZID=W. Europe Standard Time:20261214T100000", "EXDATE;TZID=W. Europe Standard Time:20261228T100000",
		"TZID:W. Europe Standard Time", "LAST-MODIFIED:20261209T120000Z"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if _, _, err := davobj.ParseCalendar([]byte(out), nil); err != nil {
		t.Fatal(err)
	}
	if got := decodeEvent(t, out); got["title"] != "Planning" || !jsonEqual(got["recurrenceOverrides"], norm(old)["recurrenceOverrides"]) {
		t.Errorf("read back: %v", got)
	}
}

// An event written from JSCalendar alone reads back the same, and is a
// calendar object CalDAV takes, with the zone's definition.
func TestEventFromJSCalendar(t *testing.T) {
	js := map[string]any{"@type": "Event", "uid": "new-1", "title": "Workshop", "start": "2027-03-26T09:00:00",
		"timeZone": "Europe/Berlin", "duration": "PT1H30M", "status": "tentative", "freeBusyStatus": "free",
		"privacy": "private", "keywords": map[string]any{"work": true}, "color": "#336699",
		"locations":        map[string]any{"l1": map[string]any{"@type": "Location", "name": "Hall B"}},
		"virtualLocations": map[string]any{"v1": map[string]any{"@type": "VirtualLocation", "uri": "https://meet.example.org/x", "name": "Video"}},
		"recurrenceRules":  []any{map[string]any{"@type": "RecurrenceRule", "frequency": "daily", "count": 5}},
		"recurrenceOverrides": map[string]any{
			"2027-03-28T09:00:00": map[string]any{"excluded": true},
			"2027-03-29T09:00:00": map[string]any{"title": "Workshop (short)", "duration": "PT45M"},
		},
		"organizerCalendarAddress": "mailto:alice@example.org",
		"participants": map[string]any{
			"me":  map[string]any{"@type": "Participant", "calendarAddress": "mailto:alice@example.org", "name": "Alice", "roles": map[string]any{"owner": true, "attendee": true}, "participationStatus": "accepted"},
			"bob": map[string]any{"@type": "Participant", "calendarAddress": "mailto:bob@example.org", "roles": map[string]any{"attendee": true, "optional": true}, "expectReply": true},
		},
		"alerts": map[string]any{"a": map[string]any{"@type": "Alert", "trigger": map[string]any{"@type": "OffsetTrigger", "offset": "-PT1H"}}},
	}
	cal := newCalendar()
	if msg := writeEvent(cal, map[string]any{}, js, time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)); msg != "" {
		t.Fatal(msg)
	}
	out := davobj.EncodeCalendar(cal)
	if _, _, err := davobj.ParseCalendar(out, nil); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"BEGIN:VTIMEZONE", "TZID:Europe/Berlin", "DTSTART;TZID=Europe/Berlin:20270326T090000",
		"DTEND;TZID=Europe/Berlin:20270326T103000", "RRULE:FREQ=DAILY;COUNT=5", "EXDATE;TZID=Europe/Berlin:20270328T090000",
		"RECURRENCE-ID;TZID=Europe/Berlin:20270329T090000", "TRANSP:TRANSPARENT", "CLASS:PRIVATE", "STATUS:TENTATIVE",
		"ROLE=OPT-PARTICIPANT", "RSVP=TRUE", "ORGANIZER;CN=Alice", "TRIGGER:-PT1H"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	got := decodeEvent(t, string(out))
	for _, k := range []string{"title", "start", "timeZone", "duration", "status", "freeBusyStatus", "privacy", "keywords", "color",
		"recurrenceRules", "organizerCalendarAddress"} {
		want := norm(js)[k]
		if k == "recurrenceRules" {
			want = []any{map[string]any{"@type": "RecurrenceRule", "frequency": "daily", "count": float64(5)}}
		}
		if !jsonEqual(got[k], want) {
			t.Errorf("%s = %v, want %v", k, got[k], want)
		}
	}
	short := obj(obj(got["recurrenceOverrides"])["2027-03-29T09:00:00"])
	if short["title"] != "Workshop (short)" || short["duration"] != "PT45M" {
		t.Errorf("override %v", short)
	}
	if obj(obj(got["participants"])["bob"])["expectReply"] != true || obj(obj(obj(got["participants"])["me"])["roles"])["owner"] != true {
		t.Errorf("participants %v", got["participants"])
	}

	// Things that are not valid are refused, not stored halfway.
	for _, bad := range []map[string]any{
		{"start": "2027-03-26T09:00:00", "timeZone": "Mars/Olympus"},
		{"start": "2027-03-26T09:00:00", "duration": "one hour"},
		{"start": "2027-03-26T09:00:00", "unknownProperty": true},
		{"start": "2027-03-26T09:00:00", "recurrenceRules": []any{map[string]any{"frequency": "fortnightly"}}},
		{"start": "2027-03-26T09:00:00", "participants": map[string]any{"x": map[string]any{"calendarAddress": "mailto:x@example.org"}}},
	} {
		bad["uid"] = "bad"
		if msg := writeEvent(newCalendar(), map[string]any{}, bad, time.Now()); msg == "" {
			t.Errorf("accepted %v", bad)
		}
	}
}

func TestDurations(t *testing.T) {
	for in, want := range map[string]string{"PT1H30M": "PT1H30M", "P1D": "P1D", "P1W": "P7D", "-PT15M": "-PT15M", "PT0S": "PT0S", "P1DT2H": "P1DT2H"} {
		d, c, ok := parseDuration(in)
		if !ok || formatDuration(d, c) != want {
			t.Errorf("%s: %v %v %v → %s", in, d, c, ok, formatDuration(d, c))
		}
	}
	for _, bad := range []string{"", "P", "PT", "1H", "P1Y", "PT1.5H"} {
		if _, _, ok := parseDuration(bad); ok {
			t.Errorf("%q read as a duration", bad)
		}
	}
}

func TestTimezoneDefinition(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	tz := davobj.Timezone(loc, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	cal := newCalendar()
	cal.Children = append(cal.Children, tz)
	out := string(davobj.EncodeCalendar(cal))
	for _, want := range []string{"BEGIN:DAYLIGHT", "BEGIN:STANDARD", "RRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU", "RRULE:FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU",
		"TZOFFSETFROM:+0100", "TZOFFSETTO:+0200"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	// A zone written with that definition is read as the zone.
	zone, exact := davobj.Zone(cal, "Europe/Berlin")
	if !exact || zone.String() != "Europe/Berlin" {
		t.Errorf("zone %v %v", zone, exact)
	}
}
