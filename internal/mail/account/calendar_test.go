package account

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/davobj"
	"github.com/ownlabs-dev/ownmail/internal/mail/mailtest"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

func putEvent(t *testing.T, e *env, sid, name, ics string) {
	t.Helper()
	ctx := context.Background()
	st := e.srv.Store()
	if err := st.EnsureDefaultDAVCollections(ctx, sid); err != nil {
		t.Fatal(err)
	}
	c, err := st.DAVCollection(ctx, sid, davobj.Calendar, storage.DefaultCalendar)
	if err != nil {
		t.Fatal(err)
	}
	data := []byte(strings.ReplaceAll(ics, "\n", "\r\n"))
	info, _, err := davobj.ParseCalendar(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutDAVObject(ctx, c, name, data, info, storage.PutCondition{}); err != nil {
		t.Fatal(err)
	}
}

// The calendar in the browser reads the events of a span with series
// expanded, and the busy times of others of the organisation.
func TestCalendar(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie := e.signIn(address, password)
	putEvent(t, e, idAlice, "weekly.ics", `BEGIN:VCALENDAR
VERSION:2.0
PRODID:x
BEGIN:VEVENT
UID:weekly
DTSTAMP:20260101T000000Z
DTSTART;TZID=Europe/Berlin:20260302T090000
DTEND;TZID=Europe/Berlin:20260302T100000
RRULE:FREQ=WEEKLY;COUNT=3
SUMMARY:Team
ORGANIZER:mailto:bob@example.org
ATTENDEE;PARTSTAT=NEEDS-ACTION;CN=Alice:mailto:alice@example.org
ATTENDEE;PARTSTAT=ACCEPTED:mailto:bob@example.org
END:VEVENT
END:VCALENDAR
`)
	putEvent(t, e, idAlice, "day.ics", `BEGIN:VCALENDAR
VERSION:2.0
PRODID:x
BEGIN:VEVENT
UID:day
DTSTAMP:20260101T000000Z
DTSTART;VALUE=DATE:20260305
SUMMARY:Holiday
END:VEVENT
END:VCALENDAR
`)
	rec := e.do(req{method: "GET", path: "/account/api/calendar?start=2026-03-01T00:00:00Z&end=2026-04-01T00:00:00Z", cookie: cookie})
	want(t, rec, 200, "")
	var out struct {
		Calendars []calendarView `json:"calendars"`
		Events    []eventView    `json:"events"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.Calendars) != 1 || !strings.HasPrefix(out.Calendars[0].Href, "/dav/calendars/alice@example.org/") {
		t.Fatalf("calendars %+v", out.Calendars)
	}
	var team, holiday int
	for _, ev := range out.Events {
		switch ev.Summary {
		case "Team":
			team++
			if ev.MyAnswer != "NEEDS-ACTION" || ev.Editable || !ev.Recurring || ev.RecurrenceID == "" || ev.Organizer.Email != "bob@example.org" {
				t.Errorf("team %+v", ev)
			}
		case "Holiday":
			holiday++
			if !ev.AllDay || ev.Start != "2026-03-05" || ev.End != "2026-03-06" || !ev.Editable || ev.MyAnswer != "" {
				t.Errorf("holiday %+v", ev)
			}
		}
	}
	if team != 3 || holiday != 1 {
		t.Fatalf("events %+v", out.Events)
	}
	want(t, e.do(req{method: "GET", path: "/account/api/calendar?start=2026-01-01T00:00:00Z&end=2026-06-01T00:00:00Z", cookie: cookie}), 400, "two months")

	// Bob's busy times; an unknown address isn't.
	putEvent(t, e, mailtest.ID('b'), "b.ics", `BEGIN:VCALENDAR
VERSION:2.0
PRODID:x
BEGIN:VEVENT
UID:b1
DTSTAMP:20260101T000000Z
DTSTART:20260303T100000Z
DTEND:20260303T110000Z
SUMMARY:Secret
END:VEVENT
END:VCALENDAR
`)
	rec = e.do(req{method: "GET", path: "/account/api/calendar/busy?start=2026-03-03T00:00:00Z&end=2026-03-04T00:00:00Z&address=bob@example.org&address=nobody@example.org", cookie: cookie})
	want(t, rec, 200, `"start":"2026-03-03T10:00:00Z","end":"2026-03-03T11:00:00Z"`)
	if strings.Contains(rec.Body.String(), "Secret") || !strings.Contains(rec.Body.String(), `{"address":"nobody@example.org","known":false`) {
		t.Fatalf("busy %s", rec.Body)
	}
	want(t, e.do(req{method: "GET", path: "/account/api/calendar/rooms", cookie: cookie}), 200, `{"rooms":[]}`)
	want(t, e.do(req{method: "GET", path: "/account/api/calendar?start=2026-03-01T00:00:00Z&end=2026-04-01T00:00:00Z"}), 401, "")
}

// Tasks are read from the calendars that take them.
func TestTasks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie := e.signIn(address, password)
	putEvent(t, e, idAlice, "t1.ics", `BEGIN:VCALENDAR
VERSION:2.0
PRODID:x
BEGIN:VTODO
UID:t1
DTSTAMP:20260101T000000Z
SUMMARY:Buy milk
DUE;VALUE=DATE:20260310
PRIORITY:1
END:VTODO
END:VCALENDAR
`)
	putEvent(t, e, idAlice, "t2.ics", `BEGIN:VCALENDAR
VERSION:2.0
PRODID:x
BEGIN:VTODO
UID:t2
DTSTAMP:20260101T000000Z
SUMMARY:Call Bob
DUE;TZID=Europe/Berlin:20260311T150000
STATUS:COMPLETED
COMPLETED:20260311T120000Z
END:VTODO
END:VCALENDAR
`)
	rec := e.do(req{method: "GET", path: "/account/api/tasks", cookie: cookie})
	want(t, rec, 200, "")
	var out struct {
		Lists []calendarView `json:"lists"`
		Tasks []taskView     `json:"tasks"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.Lists) != 1 || len(out.Tasks) != 2 {
		t.Fatalf("%+v", out)
	}
	byName := map[string]taskView{}
	for _, x := range out.Tasks {
		byName[x.Summary] = x
	}
	if m := byName["Buy milk"]; m.Due != "2026-03-10" || m.Done || m.Priority != 1 || !strings.HasSuffix(m.Href, "/t1.ics") {
		t.Fatalf("milk %+v", m)
	}
	if b := byName["Call Bob"]; b.Due != "2026-03-11T14:00:00Z" || !b.Done || b.Completed != "2026-03-11T12:00:00Z" {
		t.Fatalf("bob %+v", b)
	}
}

// The calendars of shared mailboxes with a grant show too, with the
// rights of the grant.
func TestCalendarOfSharedMailbox(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cfg := *e.cfg
	cfg.Mailboxes = append(append([]config.Mailbox{}, cfg.Mailboxes...),
		config.Mailbox{StorageID: mailtest.ID('d'), Address: "team@example.org", Kind: config.KindShared,
			Grants: []config.Grant{{StorageID: idAlice, Rights: []string{"write"}}}},
		config.Mailbox{StorageID: mailtest.ID('e'), Address: "news@example.org", Kind: config.KindShared,
			Grants: []config.Grant{{StorageID: idAlice, Rights: []string{"read"}}}})
	if err := e.srv.Load(context.Background(), &cfg); err != nil {
		t.Fatal(err)
	}
	cookie := e.signIn(address, password)
	putEvent(t, e, mailtest.ID('d'), "team.ics", "BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:x\nBEGIN:VEVENT\nUID:tm\nDTSTAMP:20260101T000000Z\nDTSTART:20260303T100000Z\nDTEND:20260303T110000Z\nSUMMARY:Team day\nEND:VEVENT\nEND:VCALENDAR\n")
	rec := e.do(req{method: "GET", path: "/account/api/calendar?start=2026-03-01T00:00:00Z&end=2026-04-01T00:00:00Z", cookie: cookie})
	want(t, rec, 200, `"summary":"Team day"`)
	var out struct {
		Calendars []calendarView `json:"calendars"`
		Events    []eventView    `json:"events"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	byOwner := map[string]calendarView{}
	for _, c := range out.Calendars {
		byOwner[c.Owner] = c
	}
	team, news := byOwner["team@example.org"], byOwner["news@example.org"]
	if !team.Writable || news.Writable || news.ID == "" || !strings.Contains(team.Href, "/shared~") {
		t.Fatalf("calendars %+v", out.Calendars)
	}
	for _, ev := range out.Events {
		if ev.Summary == "Team day" && (ev.Calendar != team.ID || !ev.Editable) {
			t.Fatalf("event %+v", ev)
		}
	}
}
