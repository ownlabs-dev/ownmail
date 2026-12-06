package account

import (
	"encoding/json"
	"strings"
	"testing"
)

// An invitation from outside, as it comes in a message: what it says, who
// of the mailbox is invited, and whether it is in a calendar already.
func TestCalendarInvitation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie := e.signIn(address, password)
	invite := strings.ReplaceAll(`BEGIN:VCALENDAR
VERSION:2.0
PRODID:other
METHOD:REQUEST
BEGIN:VEVENT
UID:ext-1@other.example
DTSTAMP:20260101T000000Z
SEQUENCE:2
DTSTART:20260410T090000Z
DTEND:20260410T100000Z
RRULE:FREQ=WEEKLY;COUNT=3
SUMMARY:Quarterly review
LOCATION:Their office
ORGANIZER;CN=Olga:mailto:olga@other.example
ATTENDEE;PARTSTAT=NEEDS-ACTION;RSVP=TRUE:mailto:`+address+`
ATTENDEE;PARTSTAT=ACCEPTED:mailto:olga@other.example
END:VEVENT
END:VCALENDAR
`, "\n", "\r\n")
	read := func() invitationView {
		t.Helper()
		rec := e.do(req{method: "POST", path: "/account/api/calendar/invitation", body: icsBody(invite), cookie: cookie})
		want(t, rec, 200, `"uid":"ext-1@other.example"`)
		var v invitationView
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := read()
	if v.Method != "REQUEST" || v.Sequence != 2 || v.Me != address || v.Organizer || v.Existing != nil {
		t.Fatalf("invitation %+v", v)
	}
	if v.Event.Summary != "Quarterly review" || v.Event.Start != "2026-04-10T09:00:00Z" || !v.Event.Recurring ||
		v.Event.Rule != "FREQ=WEEKLY;COUNT=3" || v.Event.Organizer == nil || v.Event.Organizer.Email != "olga@other.example" {
		t.Fatalf("event %+v", v.Event)
	}
	if !strings.HasSuffix(v.Target, "/calendar/") || v.Event.Href != "" || v.Event.Editable {
		t.Fatalf("target %q, event %+v", v.Target, v.Event)
	}

	// Already in the calendar (accepted, an older version): found, with
	// the answer and the version kept there.
	stored := strings.Replace(strings.Replace(invite, "METHOD:REQUEST\r\n", "", 1), "SEQUENCE:2", "SEQUENCE:1", 1)
	stored = strings.Replace(stored, "PARTSTAT=NEEDS-ACTION;RSVP=TRUE", "PARTSTAT=ACCEPTED", 1)
	putEvent(t, e, idAlice, "ext.ics", strings.ReplaceAll(stored, "\r\n", "\n"))
	v = read()
	if v.Existing == nil || v.Existing.Sequence != 1 || v.Existing.MyAnswer != "ACCEPTED" || v.Existing.Cancelled ||
		!strings.HasSuffix(v.Existing.Href, "/calendar/ext.ics") || v.Existing.ETag == "" {
		t.Fatalf("existing %+v", v.Existing)
	}

	// Not a calendar, or too large: refused.
	rec := e.do(req{method: "POST", path: "/account/api/calendar/invitation", body: icsBody("hello"), cookie: cookie})
	want(t, rec, 422, "invitation_unreadable")
	rec = e.do(req{method: "POST", path: "/account/api/calendar/invitation", body: "{", cookie: cookie})
	want(t, rec, 422, "invitation_unreadable")
	rec = e.do(req{method: "POST", path: "/account/api/calendar/invitation", body: icsBody(strings.Repeat("x", maxInvitation+1)), cookie: cookie})
	want(t, rec, 413, "invitation_too_large")
	// Only for the signed-in.
	rec = e.do(req{method: "POST", path: "/account/api/calendar/invitation", body: icsBody(invite)})
	if rec.Code != 401 {
		t.Fatalf("without a session: %d", rec.Code)
	}
}

func icsBody(ics string) string {
	b, _ := json.Marshal(map[string]string{"ics": ics})
	return string(b)
}
