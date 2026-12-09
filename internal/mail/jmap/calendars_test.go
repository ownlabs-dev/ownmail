package jmap

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/davobj"
)

func (e *env) bob(calls ...[]any) [][]any { return e.call("bob@example.org", "bob-pw", calls...) }

func calendarID(t *testing.T, r [][]any) string {
	t.Helper()
	for _, c := range want(t, r[0], "Calendar/get")["list"].([]any) {
		if c.(map[string]any)["isDefault"] == true {
			return c.(map[string]any)["id"].(string)
		}
	}
	t.Fatalf("no default calendar: %v", r)
	return ""
}

// Calendars over JMAP: the session, the calendars, an event created,
// read, found, changed (keeping what JMAP doesn't show), one occurrence
// of a series changed and left out, the changes since a state, and the
// rights of shared mailboxes.
func TestCalendars(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	resp := e.do("alice@example.org", "alice-pw", "GET", "/jmap/session", "", nil)
	var session map[string]any
	json.NewDecoder(resp.Body).Decode(&session)
	resp.Body.Close()
	if obj(session["capabilities"])[capCalendars] == nil || obj(session["primaryAccounts"])[capCalendars] != idAlice {
		t.Fatalf("session %v", session)
	}
	if obj(obj(obj(obj(session["accounts"])[idAlice])["accountCapabilities"])[capCalendars])["mayCreateCalendar"] != true {
		t.Fatalf("account capabilities %v", obj(session["accounts"])[idAlice])
	}

	r := e.alice([]any{"Calendar/get", map[string]any{"accountId": idAlice}, "0"},
		[]any{"CalendarEvent/get", map[string]any{"accountId": idAlice}, "1"})
	calID := calendarID(t, r)
	state0 := want(t, r[1], "CalendarEvent/get")["state"].(string)

	// A calendar of one's own: created, renamed, coloured.
	r = e.alice([]any{"Calendar/set", map[string]any{"accountId": idAlice, "create": map[string]any{
		"w": map[string]any{"name": "Work", "color": "#336699"}, "noname": map[string]any{"color": "#000000"},
	}}, "0"}, []any{"Calendar/set", map[string]any{"accountId": idAlice, "update": map[string]any{
		"#w": map[string]any{"name": "Office", "isVisible": true}, calID: map[string]any{"sortOrder": 5},
	}}, "1"}, []any{"Calendar/get", map[string]any{"accountId": idAlice, "ids": []string{"#w"}}, "2"})
	set := want(t, r[0], "Calendar/set")
	workID := obj(obj(set["created"])["w"])["id"].(string)
	if obj(set["notCreated"])["noname"] == nil {
		t.Fatalf("calendar without name created: %v", set)
	}
	set = want(t, r[1], "Calendar/set")
	if obj(set["updated"])[workID] != nil || len(obj(set["updated"])) != 1 || obj(set["notUpdated"])[calID] == nil {
		t.Fatalf("calendar update: %v", set)
	}
	if got := want(t, r[2], "Calendar/get")["list"].([]any)[0].(map[string]any); got["name"] != "Office" || got["color"] != "#336699" {
		t.Fatalf("calendar %v", got)
	}

	// An event, and one with something not valid.
	r = e.alice([]any{"CalendarEvent/set", map[string]any{"accountId": idAlice, "create": map[string]any{
		"m": map[string]any{"calendarIds": map[string]any{calID: true}, "title": "Standup", "start": "2027-01-04T09:00:00",
			"timeZone": "Europe/Berlin", "duration": "PT15M",
			"recurrenceRules": []any{map[string]any{"@type": "RecurrenceRule", "frequency": "weekly", "count": 10}}},
		"bad": map[string]any{"title": "No start"},
	}}, "0"}, []any{"CalendarEvent/get", map[string]any{"accountId": idAlice, "ids": []string{"#m"},
		"properties": []string{"title", "start", "timeZone", "calendarIds", "isOrigin", "utcStart", "utcEnd"}}, "1"})
	set = want(t, r[0], "CalendarEvent/set")
	evID := obj(obj(set["created"])["m"])["id"].(string)
	if obj(set["notCreated"])["bad"] == nil {
		t.Fatalf("event without start created: %v", set)
	}
	got := want(t, r[1], "CalendarEvent/get")["list"].([]any)[0].(map[string]any)
	if got["title"] != "Standup" || got["isOrigin"] != true || got["utcStart"] != "2027-01-04T08:00:00Z" || got["utcEnd"] != "2027-01-04T08:15:00Z" ||
		obj(got["calendarIds"])[calID] != true {
		t.Fatalf("event %v", got)
	}

	// Another program adds a line JMAP doesn't map; it stays when the
	// event changes over JMAP. CalDAV sees the change.
	st := e.srv.Store()
	colls, _ := st.DAVCollections(t.Context(), idAlice, davobj.Calendar)
	var name string
	for _, c := range colls {
		objs, _ := st.DAVObjects(t.Context(), c, 0, 0)
		for _, o := range objs {
			if eventJID(o.ID) != evID {
				continue
			}
			name = o.Name
			data, _ := st.ReadDAVObject(o)
			withX := strings.Replace(string(data), "END:VEVENT", "X-OTHER-PROGRAM:keep me\r\nEND:VEVENT", 1)
			info, _, err := davobj.ParseCalendar([]byte(withX), nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := st.PutDAVObject(t.Context(), c, o.Name, []byte(withX), info, putAny()); err != nil {
				t.Fatal(err)
			}
		}
	}
	r = e.alice([]any{"CalendarEvent/set", map[string]any{"accountId": idAlice, "update": map[string]any{
		evID: map[string]any{"title": "Daily standup", "locations": map[string]any{"l": map[string]any{"@type": "Location", "name": "Kitchen"}}},
	}}, "0"})
	if obj(want(t, r[0], "CalendarEvent/set")["updated"])[evID] != nil {
		t.Fatalf("update %v", r)
	}
	req, _ := http.NewRequest("GET", e.http.URL+"/dav/calendars/alice@example.org/calendar/"+name, nil)
	req.Host = "mail.example.net"
	req.SetBasicAuth("alice@example.org", "alice-pw")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	for _, w := range []string{"SUMMARY:Daily standup", "LOCATION;X-JMAP-ID=l:Kitchen", "X-OTHER-PROGRAM:keep me", "RRULE:FREQ=WEEKLY;COUNT=10"} {
		if !strings.Contains(string(body), w) {
			t.Errorf("CalDAV: missing %q in\n%s", w, body)
		}
	}

	// Occurrences: a query that expands the series, one occurrence
	// moved and one left out.
	r = e.alice([]any{"CalendarEvent/query", map[string]any{"accountId": idAlice, "expandRecurrences": true,
		"filter": map[string]any{"after": "2027-01-01T00:00:00", "before": "2027-02-01T00:00:00"}, "sort": []any{map[string]any{"property": "start"}}}, "0"})
	occ := ids(want(t, r[0], "CalendarEvent/query")["ids"])
	if len(occ) != 4 || occ[0] != evID+"_20270104T090000" {
		t.Fatalf("occurrences %v", occ)
	}
	r = e.alice([]any{"CalendarEvent/set", map[string]any{"accountId": idAlice,
		"update":  map[string]any{occ[1]: map[string]any{"start": "2027-01-11T10:00:00", "title": "Late standup"}},
		"destroy": []string{occ[2]}}, "0"},
		[]any{"CalendarEvent/get", map[string]any{"accountId": idAlice, "ids": []string{evID, occ[1], occ[2]}}, "1"})
	set = want(t, r[0], "CalendarEvent/set")
	if len(obj(set["updated"])) != 1 || len(set["destroyed"].([]any)) != 1 {
		t.Fatalf("occurrences changed: %v", set)
	}
	get := want(t, r[1], "CalendarEvent/get")
	if len(get["list"].([]any)) != 2 || ids(get["notFound"])[0] != occ[2] {
		t.Fatalf("get %v", get)
	}
	series, late := get["list"].([]any)[0].(map[string]any), get["list"].([]any)[1].(map[string]any)
	ov := obj(series["recurrenceOverrides"])
	if !jsonEqual(ov["2027-01-11T09:00:00"], map[string]any{"start": "2027-01-11T10:00:00", "title": "Late standup"}) ||
		obj(ov["2027-01-18T09:00:00"])["excluded"] != true {
		t.Fatalf("overrides %v", ov)
	}
	if late["title"] != "Late standup" || late["baseEventId"] != evID || late["recurrenceId"] != "2027-01-11T09:00:00" {
		t.Fatalf("occurrence %v", late)
	}

	// The changes since the first state: one event created.
	r = e.alice([]any{"CalendarEvent/changes", map[string]any{"accountId": idAlice, "sinceState": state0}, "0"})
	ch := want(t, r[0], "CalendarEvent/changes")
	if c := ids(ch["created"]); len(c) != 1 || c[0] != evID {
		t.Fatalf("changes %v", ch)
	}

	// A calendar with events stays unless they go with it.
	r = e.alice([]any{"CalendarEvent/set", map[string]any{"accountId": idAlice, "update": map[string]any{
		evID: map[string]any{"calendarIds": map[string]any{workID: true}}}}, "0"},
		[]any{"Calendar/set", map[string]any{"accountId": idAlice, "destroy": []string{workID}}, "1"},
		[]any{"Calendar/set", map[string]any{"accountId": idAlice, "destroy": []string{workID}, "onDestroyRemoveEvents": true}, "2"},
		[]any{"CalendarEvent/query", map[string]any{"accountId": idAlice}, "3"})
	if moved := obj(obj(want(t, r[0], "CalendarEvent/set")["updated"])[evID]); moved["id"] == nil {
		t.Fatalf("moved %v", r[0])
	}
	if obj(obj(want(t, r[1], "Calendar/set")["notDestroyed"])[workID])["type"] != "calendarHasEvent" {
		t.Fatalf("destroyed with events: %v", r[1])
	}
	if len(want(t, r[2], "Calendar/set")["destroyed"].([]any)) != 1 || len(want(t, r[3], "CalendarEvent/query")["ids"].([]any)) != 0 {
		t.Fatalf("destroy %v %v", r[2], r[3])
	}

	// A shared mailbox with write: its calendars, written; one with read
	// only: read, not written.
	r = e.alice([]any{"Calendar/get", map[string]any{"accountId": idTeam}, "0"},
		[]any{"Calendar/get", map[string]any{"accountId": idRead}, "1"})
	teamCal := calendarID(t, r[:1])
	readCal := want(t, r[1], "Calendar/get")["list"].([]any)[0].(map[string]any)
	if obj(readCal["myRights"])["mayWriteAll"] != false {
		t.Fatalf("read-only calendar %v", readCal)
	}
	r = e.alice([]any{"CalendarEvent/set", map[string]any{"accountId": idTeam, "create": map[string]any{
		"t": map[string]any{"calendarIds": map[string]any{teamCal: true}, "title": "Team lunch", "start": "2027-01-05T12:00:00", "timeZone": "Europe/Berlin"}}}, "0"},
		[]any{"CalendarEvent/set", map[string]any{"accountId": idRead, "create": map[string]any{
			"n": map[string]any{"calendarIds": map[string]any{readCal["id"].(string): true}, "title": "No", "start": "2027-01-05T12:00:00"}}}, "1"})
	if obj(want(t, r[0], "CalendarEvent/set")["created"])["t"] == nil {
		t.Fatalf("team event: %v", r[0])
	}
	if obj(obj(want(t, r[1], "CalendarEvent/set")["notCreated"])["n"])["type"] != "forbidden" {
		t.Fatalf("read-only event: %v", r[1])
	}
}

// An invitation over JMAP reaches the attendee's calendar inside the
// organisation, and the attendee's answer over JMAP reaches the
// organiser's: the same scheduling as CalDAV.
func TestCalendarScheduling(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	calID := calendarID(t, e.alice([]any{"Calendar/get", map[string]any{"accountId": idAlice}, "0"}))
	r := e.alice([]any{"CalendarEvent/set", map[string]any{"accountId": idAlice, "sendSchedulingMessages": true, "create": map[string]any{
		"i": map[string]any{"calendarIds": map[string]any{calID: true}, "title": "Review", "start": "2027-02-01T15:00:00",
			"timeZone": "Europe/Berlin", "duration": "PT1H", "organizerCalendarAddress": "mailto:alice@example.org",
			"participants": map[string]any{
				"a": map[string]any{"@type": "Participant", "calendarAddress": "mailto:alice@example.org", "roles": map[string]any{"owner": true, "attendee": true}, "participationStatus": "accepted"},
				"b": map[string]any{"@type": "Participant", "calendarAddress": "mailto:bob@example.org", "roles": map[string]any{"attendee": true}, "expectReply": true},
			}}}}, "0"})
	aliceEv := obj(obj(want(t, r[0], "CalendarEvent/set")["created"])["i"])["id"].(string)

	// Bob's copy arrives through the scheduling worker.
	var bobEv map[string]any
	waitFor(t, func() bool {
		list := want(t, e.bob([]any{"CalendarEvent/get", map[string]any{"accountId": idBob}, "0"})[0], "CalendarEvent/get")["list"].([]any)
		if len(list) == 1 {
			bobEv = list[0].(map[string]any)
			return true
		}
		return false
	})
	if bobEv["title"] != "Review" || bobEv["isOrigin"] != false {
		t.Fatalf("bob's copy %v", bobEv)
	}
	var bobKey string
	for k, p := range obj(bobEv["participants"]) {
		if obj(p)["calendarAddress"] == "mailto:bob@example.org" {
			bobKey = k
		}
	}
	r = e.bob([]any{"CalendarEvent/set", map[string]any{"accountId": idBob, "sendSchedulingMessages": true, "update": map[string]any{
		bobEv["id"].(string): map[string]any{"participants/" + bobKey + "/participationStatus": "accepted"}}}, "0"})
	if len(obj(want(t, r[0], "CalendarEvent/set")["updated"])) != 1 {
		t.Fatalf("answer %v", r)
	}
	waitFor(t, func() bool {
		ev := want(t, e.alice([]any{"CalendarEvent/get", map[string]any{"accountId": idAlice, "ids": []string{aliceEv}}, "0"})[0], "CalendarEvent/get")["list"].([]any)[0].(map[string]any)
		for _, p := range obj(ev["participants"]) {
			if obj(p)["calendarAddress"] == "mailto:bob@example.org" {
				return obj(p)["participationStatus"] == "accepted"
			}
		}
		return false
	})

	// The organiser cancels: deleting with scheduling takes it out of
	// bob's calendar (cancelled).
	e.alice([]any{"CalendarEvent/set", map[string]any{"accountId": idAlice, "sendSchedulingMessages": true, "destroy": []string{aliceEv}}, "0"})
	waitFor(t, func() bool {
		list := want(t, e.bob([]any{"CalendarEvent/get", map[string]any{"accountId": idBob}, "0"})[0], "CalendarEvent/get")["list"].([]any)
		return len(list) == 0 || list[0].(map[string]any)["status"] == "cancelled"
	})
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A program waiting for changes of the events hears of an invitation
// delivered into the calendar by the server.
func TestCalendarPush(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	resp := e.do("bob@example.org", "bob-pw", "GET", "/jmap/eventsource?types=CalendarEvent&closeafter=state&ping=0", "", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("event source %d", resp.StatusCode)
	}
	done := make(chan string, 1)
	go func() {
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		done <- string(b)
	}()
	time.Sleep(100 * time.Millisecond)
	calID := calendarID(t, e.alice([]any{"Calendar/get", map[string]any{"accountId": idAlice}, "0"}))
	e.alice([]any{"CalendarEvent/set", map[string]any{"accountId": idAlice, "sendSchedulingMessages": true, "create": map[string]any{
		"i": map[string]any{"calendarIds": map[string]any{calID: true}, "title": "Coffee", "start": "2027-02-02T10:00:00",
			"timeZone": "Europe/Berlin", "organizerCalendarAddress": "mailto:alice@example.org",
			"participants": map[string]any{
				"b": map[string]any{"@type": "Participant", "calendarAddress": "mailto:bob@example.org", "roles": map[string]any{"attendee": true}},
			}}}}, "0"})
	select {
	case s := <-done:
		if !strings.Contains(s, `"CalendarEvent"`) || !strings.Contains(s, idBob) || strings.Contains(s, `"Email"`) {
			t.Fatalf("events %q", s)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no state event")
	}
}
