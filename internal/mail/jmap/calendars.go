package jmap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/dav"
	"github.com/ownlabs-dev/ownmail/internal/mail/davobj"
	"github.com/ownlabs-dev/ownmail/internal/mail/sched"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// JMAP for Calendars (draft-ietf-jmap-calendars) on the calendars of the
// calendar tree: Calendar (the calendars a CalDAV program of the signed-in
// mailbox sees in an account: in its own, its own and those shared with
// it; in a shared mailbox's, that mailbox's), CalendarEvent (each event, as
// JSCalendar, jscalendar.go) and ParticipantIdentity (the addresses the
// account schedules as). Rights, changes and scheduling are those of
// CalDAV (package dav): writing an event with sendSchedulingMessages sends
// invitations, answers and bookings as a PUT does. Tasks stay on CalDAV.
//
// The state of the events is the epoch and each calendar's change counter,
// as for the contacts.

const capCalendars = "urn:ietf:params:jmap:calendars"

// CalendarBackend is what the calendars need of package dav (*dav.Handler).
type CalendarBackend interface {
	CalendarViews(ctx context.Context, user, owner *config.Mailbox) ([]dav.View, error)
	PutEvent(ctx context.Context, c dav.Caller, v dav.View, name string, old *storage.DAVObject, data []byte, schedule bool) (storage.DAVObject, error)
	DeleteEvent(ctx context.Context, c dav.Caller, v dav.View, o storage.DAVObject, schedule bool) error
	UpdateCalendar(ctx context.Context, c dav.Caller, v dav.View, ch dav.CalendarChange) error
	CreateCalendar(ctx context.Context, c dav.Caller, name, color, description string) (storage.DAVCollection, error)
	DeleteCalendar(ctx context.Context, c dav.Caller, v dav.View) error
}

// Limits of the calendars.
const (
	// maxExpandDays bounds the range of a query that expands recurrences.
	maxExpandDays = 400
	// expandBudget bounds the occurrences one query looks at.
	expandBudget = 200_000
)

func calJID(collID string) string  { return "c" + collID }
func eventJID(objID string) string { return "v" + objID }

// instanceJID is the id of one occurrence of a series: the event's id and
// the occurrence's start (a LocalDateTime without - and :).
func instanceJID(objID, key string) string {
	return eventJID(objID) + "_" + strings.NewReplacer("-", "", ":", "").Replace(key)
}

// splitJID reads an event id: the object id and, for an occurrence, its
// start as a LocalDateTime.
func splitJID(id string) (objID, key string, ok bool) {
	rest, ok := strings.CutPrefix(id, "v")
	if !ok || rest == "" {
		return "", "", false
	}
	obj, k, inst := strings.Cut(rest, "_")
	if !inst {
		return obj, "", true
	}
	t, err := time.Parse(icalLocal, k)
	if err != nil {
		return "", "", false
	}
	return obj, t.Format(localLayout), true
}

func (c *call) caller() dav.Caller {
	ip := strings.Trim(c.s.client, "[]")
	if ip == "unknown" {
		ip = ""
	}
	return dav.Caller{User: c.s.me, IP: ip}
}

// calendarsOf lists an account's calendars (those that take events).
func (h *Handler) calendarsOf(ctx context.Context, me *config.Mailbox, a account) ([]dav.View, error) {
	if h.o.Calendars == nil {
		return nil, nil
	}
	views, err := h.o.Calendars.CalendarViews(ctx, me, a.box)
	if err != nil {
		return nil, err
	}
	out := views[:0]
	for _, v := range views {
		if len(v.Coll.Components) == 0 || containsStr(v.Coll.Components, davobj.CompEvent) {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Coll.ID < out[j].Coll.ID })
	return out, nil
}

func (c *call) calendars(a account) ([]dav.View, error) { return c.h.calendarsOf(c.ctx, c.s.me, a) }

func mayWrite(v dav.View) bool {
	return v.Privs.Has(dav.PrivWriteContent | dav.PrivBind | dav.PrivUnbind)
}

// isDefaultCalendar: the default calendar of the account's mailbox.
func isDefaultCalendar(v dav.View) bool {
	return v.Share == nil && v.Coll.Name == storage.DefaultCalendar
}

// calendarName is a calendar's name in its account: a shared mailbox's
// calendars are in that mailbox's account, so without its name after them
// (as CalDAV shows them in the holder's home).
func calendarName(v dav.View) string {
	if v.Team {
		if v.Coll.DisplayName != "" {
			return v.Coll.DisplayName
		}
		return v.Coll.Name
	}
	return v.DisplayName()
}

func calendarObject(v dav.View) map[string]any {
	w := mayWrite(v)
	var desc, color any
	if v.Coll.Description != "" {
		desc = v.Coll.Description
	}
	if c := v.Color(); c != "" {
		color = c
	}
	avail := "all"
	if v.Share != nil {
		avail = "none"
	}
	return map[string]any{"id": calJID(v.Coll.ID), "name": calendarName(v), "description": desc, "color": color, "sortOrder": 0,
		"isSubscribed": true, "isVisible": true, "isDefault": isDefaultCalendar(v), "includeInAvailability": avail,
		"defaultAlertsWithTime": nil, "defaultAlertsWithoutTime": nil, "timeZone": nil, "shareWith": nil,
		"myRights": map[string]any{"mayReadFreeBusy": true, "mayReadItems": true, "mayWriteAll": w, "mayWriteOwn": w,
			"mayUpdatePrivate": w, "mayRSVP": w, "mayShare": false,
			"mayDelete": v.Share != nil || v.Privs.Has(dav.PrivAll) && !isDefaultCalendar(v)}}
}

func calendarsState(list []dav.View) string {
	var sb strings.Builder
	for _, v := range list {
		sb.WriteString(v.Coll.ID + "\x00" + calendarName(v) + "\x00" + v.Color() + "\x00" + v.Coll.Description + "\x00" +
			strconv.Itoa(int(v.Privs)) + "\x01")
	}
	return hashState(sb.String())
}

func indexOfCalendar(list []dav.View, id string) int {
	for i, v := range list {
		if calJID(v.Coll.ID) == id {
			return i
		}
	}
	return -1
}

func calendarGet(c *call, raw json.RawMessage) (any, error) {
	var args getArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	list, err := c.calendars(a)
	if err != nil {
		return nil, err
	}
	out, notFound := []any{}, []string{}
	if args.IDs == nil {
		for _, v := range list {
			out = append(out, props(calendarObject(v), args.Properties))
		}
	} else {
		for _, id := range *args.IDs {
			i := indexOfCalendar(list, c.resolveID(id))
			if i < 0 {
				notFound = append(notFound, id)
				continue
			}
			out = append(out, props(calendarObject(list[i]), args.Properties))
		}
	}
	return map[string]any{"accountId": a.id(), "state": calendarsState(list), "list": out, "notFound": notFound}, nil
}

func calendarChanges(c *call, raw json.RawMessage) (any, error) {
	var args changesArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	list, err := c.calendars(a)
	if err != nil {
		return nil, err
	}
	now := calendarsState(list)
	if args.SinceState != now {
		// Which calendars came and went isn't kept: programs read them
		// again (there are few).
		return nil, errCannotCalc
	}
	return changesResponse{AccountID: a.id(), OldState: now, NewState: now, Created: []string{}, Updated: []string{}, Destroyed: []string{}}, nil
}

// calendarProps are the properties of a Calendar a program may write, and
// those it may only send with the value they have.
var calendarWritable = map[string]bool{"name": true, "color": true, "description": true}

func calendarSet(c *call, raw json.RawMessage) (any, error) {
	var args struct {
		setArgs
		OnDestroyRemoveEvents bool    `json:"onDestroyRemoveEvents"`
		OnSuccessSetIsDefault *string `json:"onSuccessSetIsDefault"`
	}
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	if err := args.check(); err != nil {
		return nil, err
	}
	if args.OnSuccessSetIsDefault != nil {
		return nil, errInvalidArgs("the default calendar can't be changed")
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	list, err := c.calendars(a)
	if err != nil {
		return nil, err
	}
	state := calendarsState(list)
	if args.IfInState != nil && *args.IfInState != state {
		return nil, &methodError{Type: "stateMismatch"}
	}
	r := newSetResponse(a.id(), state)
	be := c.h.o.Calendars
	check := func(js map[string]any, cur map[string]any) *setError {
		for k, v := range js {
			if calendarWritable[k] {
				continue
			}
			if cur != nil {
				if have, ok := cur[k]; ok && jsonEqual(have, v) {
					continue
				}
			} else if v == nil {
				continue
			}
			return invalidProps("the property "+cut(k, 50)+" can't be set here", k)
		}
		if v, ok := js["name"]; ok {
			if s, ok := v.(string); !ok || strings.TrimSpace(s) == "" {
				return invalidProps("a calendar needs a name", "name")
			}
		}
		for _, k := range []string{"color", "description"} {
			if v, ok := js[k]; ok && v != nil {
				if _, ok := v.(string); !ok {
					return invalidProps(k+" must be text", k)
				}
			}
		}
		return nil
	}
	for cid, rawCal := range args.Create {
		var js map[string]any
		if err := json.Unmarshal(rawCal, &js); err != nil || js == nil {
			r.NotCreated[cid] = invalidProps("the calendar is not a JSON object")
			continue
		}
		if !a.own {
			r.NotCreated[cid] = forbidden("Calendars are created in one's own mailbox.")
			continue
		}
		if _, ok := js["name"]; !ok {
			r.NotCreated[cid] = invalidProps("a calendar needs a name", "name")
			continue
		}
		if se := check(js, nil); se != nil {
			r.NotCreated[cid] = se
			continue
		}
		coll, err := be.CreateCalendar(c.ctx, c.caller(), strings.TrimSpace(str(js["name"])), hexColor(str(js["color"])), str(js["description"]))
		if se := calendarError(err); se != nil {
			r.NotCreated[cid] = se
			continue
		} else if err != nil {
			return nil, err
		}
		id := calJID(coll.ID)
		c.created[cid] = id
		r.Created[cid] = map[string]any{"id": id, "isDefault": false, "myRights": calendarObject(dav.View{Owner: c.s.me, Coll: coll, Privs: dav.PrivAll})["myRights"]}
	}
	for rawID, patch := range args.Update {
		i := indexOfCalendar(list, c.resolveID(rawID))
		if i < 0 {
			r.NotUpdated[rawID] = notFound()
			continue
		}
		cur := calendarObject(list[i])
		js := map[string]any{}
		bad := ""
		for k, v := range patch {
			var x any
			if json.Unmarshal(v, &x) != nil || strings.Contains(k, "/") {
				bad = k
				break
			}
			js[k] = x
		}
		if bad != "" {
			r.NotUpdated[rawID] = invalidProps("the property "+cut(bad, 50)+" can't be set here", bad)
			continue
		}
		if se := check(js, cur); se != nil {
			r.NotUpdated[rawID] = se
			continue
		}
		var ch dav.CalendarChange
		if v, ok := js["name"]; ok {
			s := strings.TrimSpace(v.(string))
			ch.Name = &s
		}
		if v, ok := js["color"]; ok {
			s := hexColor(str(v))
			ch.Color = &s
		}
		if v, ok := js["description"]; ok {
			s := str(v)
			ch.Description = &s
		}
		err := be.UpdateCalendar(c.ctx, c.caller(), list[i], ch)
		if se := calendarError(err); se != nil {
			r.NotUpdated[rawID] = se
			continue
		} else if err != nil {
			return nil, err
		}
		r.Updated[rawID] = nil
	}
	for _, rawID := range args.Destroy {
		i := indexOfCalendar(list, c.resolveID(rawID))
		if i < 0 {
			r.NotDestroyed[rawID] = notFound()
			continue
		}
		v := list[i]
		if isDefaultCalendar(v) {
			r.NotDestroyed[rawID] = forbidden("The default calendar stays.")
			continue
		}
		if v.Share == nil && !args.OnDestroyRemoveEvents {
			objs, err := c.h.o.Backend.Store().DAVObjects(c.ctx, v.Coll, 0, 0)
			if err != nil {
				return nil, err
			}
			if len(objs) > 0 {
				r.NotDestroyed[rawID] = &setError{Type: "calendarHasEvent", Description: "The calendar still has events."}
				continue
			}
		}
		err := be.DeleteCalendar(c.ctx, c.caller(), v)
		if se := calendarError(err); se != nil {
			r.NotDestroyed[rawID] = se
			continue
		} else if err != nil {
			return nil, err
		}
		r.Destroyed = append(r.Destroyed, rawID)
	}
	after, err := c.calendars(a)
	if err != nil {
		return nil, err
	}
	r.NewState = calendarsState(after)
	return r, nil
}

// hexColor is a colour as CalDAV keeps it: #rrggbb, or "".
func hexColor(s string) string {
	s = strings.TrimSpace(s)
	if len(s) == 4 && s[0] == '#' {
		return "#" + string([]byte{s[1], s[1], s[2], s[2], s[3], s[3]})
	}
	if named, ok := cssColors[strings.ToLower(s)]; ok {
		return named
	}
	return s
}

var cssColors = map[string]string{"red": "#FF0000", "green": "#008000", "blue": "#0000FF", "yellow": "#FFFF00", "orange": "#FFA500",
	"purple": "#800080", "black": "#000000", "white": "#FFFFFF", "gray": "#808080", "grey": "#808080", "pink": "#FFC0CB",
	"brown": "#A52A2A", "teal": "#008080", "navy": "#000080"}

func calendarError(err error) *setError {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, dav.ErrForbidden):
		return forbidden("This calendar may only be read.")
	case errors.Is(err, dav.ErrInvalidValue):
		return invalidProps("a name is one line, a colour is #rrggbb, a description at most 2000 characters")
	case errors.Is(err, storage.ErrTooManyCollections):
		return &setError{Type: "overQuota", Description: "There are as many calendars as there can be."}
	case errors.Is(err, storage.ErrNoCollection), errors.Is(err, storage.ErrNoShare):
		return notFound()
	}
	return nil
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// ---- events ----

// eventsState is the state of an account's events: the epoch, then each
// calendar's id and change counter.
func eventsState(list []dav.View) string {
	if len(list) == 0 {
		return "v0"
	}
	parts := []string{"v" + strconv.FormatInt(list[0].Coll.Epoch, 36)}
	for _, v := range list {
		parts = append(parts, v.Coll.ID+":"+strconv.FormatInt(v.Coll.Seq, 36))
	}
	return strings.Join(parts, ".")
}

func parseEventsState(s string) (epoch int64, seqs map[string]int64, ok bool) {
	rest, ok := strings.CutPrefix(s, "v")
	if !ok {
		return 0, nil, false
	}
	return parseCardsState("c" + rest)
}

// anEvent is an event with what it was read from.
type anEvent struct {
	obj  storage.DAVObject
	view dav.View
	cal  *ical.Calendar
	// js is the JSCalendar Event as read; full the CalendarEvent.
	js, full map[string]any
}

// readEvent reads an object of a calendar; ok false for one that is no
// event (a task) or can't be read.
func (c *call) readEvent(a account, v dav.View, o storage.DAVObject) (anEvent, bool) {
	if o.Component != davobj.CompEvent {
		return anEvent{}, false
	}
	data, err := c.h.o.Backend.Store().ReadDAVObject(o)
	if err != nil {
		return anEvent{}, false
	}
	cal, err := davobj.DecodeCalendar(data)
	if err != nil {
		return anEvent{}, false
	}
	js, ok := eventJS(cal)
	if !ok {
		return anEvent{}, false
	}
	full := deepCopy(js)
	full["id"] = eventJID(o.ID)
	full["calendarIds"] = map[string]any{calJID(v.Coll.ID): true}
	full["isDraft"] = false
	full["isOrigin"] = c.isOrigin(a, js)
	full["useDefaultAlerts"] = false
	full["mayInviteSelf"] = false
	full["mayInviteOthers"] = false
	full["hideAttendees"] = false
	if _, ok := full["updated"]; !ok {
		full["updated"] = o.Modified.UTC().Format(utcLayout)
	}
	return anEvent{obj: o, view: v, cal: cal, js: norm(js), full: full}, true
}

// isOrigin: the account organises the event (or nobody does).
func (c *call) isOrigin(a account, js map[string]any) bool {
	org := sched.Address(str(js["organizerCalendarAddress"]))
	if org == "" {
		return true
	}
	return containsStr(sched.Addresses(c.s.dir, a.box), org)
}

// events lists the events of the calendars (all when ids is nil), only
// those that may overlap [start, end) when start < end.
func (c *call) events(a account, list []dav.View, ids map[string]bool, start, end int64) ([]anEvent, error) {
	st := c.h.o.Backend.Store()
	var out []anEvent
	for _, v := range list {
		objs, err := st.DAVObjects(c.ctx, v.Coll, start, end)
		if err != nil {
			return nil, err
		}
		for _, o := range objs {
			if o.Component != davobj.CompEvent || ids != nil && !ids[eventJID(o.ID)] {
				continue
			}
			if e, ok := c.readEvent(a, v, o); ok {
				out = append(out, e)
			}
		}
	}
	return out, nil
}

// zoneOfJS is the zone of an Event's start.
func zoneOfJS(js map[string]any) (zoneOf, bool) {
	return zoneFor(js["timeZone"], js["showWithoutTime"] == true)
}

// instance is the occurrence key of the series e as its own Event; ok
// false when the series has no such occurrence.
func instance(e anEvent, key string) (map[string]any, bool) {
	js := e.full
	ov := obj(js["recurrenceOverrides"])
	patch, listed := ov[key]
	if listed && obj(patch)["excluded"] == true {
		return nil, false
	}
	if !listed {
		if js["recurrenceRules"] == nil {
			return nil, false
		}
		master, _ := events(e.cal)
		z, ok := zoneOfJS(js)
		t, ok2 := z.at(key)
		if master == nil || !ok || !ok2 {
			return nil, false
		}
		if _, _, ok := davobj.Occurrence(e.cal, master, t.UTC().Format(icalUTC)); !ok {
			return nil, false
		}
	}
	inst := deepCopy(js)
	for _, k := range []string{"recurrenceRules", "recurrenceOverrides", "excludedRecurrenceRules"} {
		delete(inst, k)
	}
	inst["start"] = key
	if p := obj(patch); len(p) > 0 {
		if bad := applyValues(inst, p); bad != "" {
			return nil, false
		}
	}
	inst["recurrenceRules"] = nil
	inst["recurrenceOverrides"] = nil
	inst["recurrenceId"] = key
	inst["recurrenceIdTimeZone"] = js["timeZone"]
	inst["baseEventId"] = js["id"]
	inst["id"] = instanceJID(strings.TrimPrefix(str(js["id"]), "v"), key)
	return inst, true
}

// utcTimes are when an Event starts and ends in UTC; floating times are
// read in zone.
func utcTimes(js map[string]any, zone *time.Location) (start, end time.Time, ok bool) {
	z, ok := zoneOfJS(js)
	if !ok {
		return start, end, false
	}
	if z.floating || z.allDay {
		z.loc = zone
	}
	start, ok = z.at(str(js["start"]))
	if !ok {
		return start, end, false
	}
	days, clock := 0, time.Duration(0)
	if js["showWithoutTime"] == true {
		days = 1
	}
	if d := str(js["duration"]); d != "" {
		days, clock, _ = parseDuration(d)
	}
	return start, start.AddDate(0, 0, days).Add(clock), true
}

func loadZone(name string) (*time.Location, error) {
	if name == "" {
		return time.UTC, nil
	}
	z, ok := zoneFor(name, false)
	if !ok {
		return nil, errInvalidArgs("timeZone is not a known time zone")
	}
	return z.loc, nil
}

func calendarEventGet(c *call, raw json.RawMessage) (any, error) {
	var args struct {
		getArgs
		RecurrenceOverridesBefore *string `json:"recurrenceOverridesBefore"`
		RecurrenceOverridesAfter  *string `json:"recurrenceOverridesAfter"`
		ReduceParticipants        bool    `json:"reduceParticipants"`
		TimeZone                  string  `json:"timeZone"`
	}
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	zone, err := loadZone(args.TimeZone)
	if err != nil {
		return nil, err
	}
	wantUTC := false
	if args.Properties != nil {
		has := map[string]bool{}
		for _, p := range *args.Properties {
			has[p] = true
		}
		wantUTC = has["utcStart"] || has["utcEnd"]
		if wantUTC && has["recurrenceOverrides"] {
			return nil, errInvalidArgs("utcStart and utcEnd can't be asked for with recurrenceOverrides")
		}
	}
	var before, after time.Time
	for _, b := range []struct {
		v *string
		t *time.Time
	}{{args.RecurrenceOverridesBefore, &before}, {args.RecurrenceOverridesAfter, &after}} {
		if b.v != nil {
			t, err := time.Parse(utcLayout, *b.v)
			if err != nil {
				return nil, errInvalidArgs("recurrenceOverridesBefore and After are times in UTC")
			}
			*b.t = t
		}
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	list, err := c.calendars(a)
	if err != nil {
		return nil, err
	}
	var want map[string]bool
	insts := map[string][]string{} // object id → occurrence keys asked for
	if args.IDs != nil {
		if len(*args.IDs) > maxObjectsInGet {
			return nil, &methodError{Type: "requestTooLarge", Description: "at most " + strconv.Itoa(maxObjectsInGet) + " ids in one /get"}
		}
		want = map[string]bool{}
		for _, id := range *args.IDs {
			obj, key, ok := splitJID(c.resolveID(id))
			if !ok {
				continue
			}
			want[eventJID(obj)] = true
			if key != "" {
				insts[obj] = append(insts[obj], key)
			}
		}
	}
	found, err := c.events(a, list, want, 0, 0)
	if err != nil {
		return nil, err
	}
	var idents []string
	if args.ReduceParticipants {
		for _, addr := range sched.Addresses(c.s.dir, a.box) {
			idents = append(idents, "mailto:"+addr)
		}
	}
	byID := map[string]map[string]any{}
	for _, e := range found {
		byID[str(e.full["id"])] = e.full
		for _, key := range insts[e.obj.ID] {
			if inst, ok := instance(e, key); ok {
				byID[str(inst["id"])] = inst
			}
		}
	}
	shape := func(js map[string]any) map[string]any {
		js = deepCopy(js)
		if wantUTC {
			if s, e, ok := utcTimes(js, zone); ok {
				js["utcStart"], js["utcEnd"] = s.UTC().Format(utcLayout), e.UTC().Format(utcLayout)
			}
		}
		if args.RecurrenceOverridesBefore != nil || args.RecurrenceOverridesAfter != nil {
			if ov := obj(js["recurrenceOverrides"]); ov != nil {
				z, _ := zoneOfJS(js)
				if z.floating || z.allDay {
					z.loc = zone
				}
				for k := range ov {
					t, ok := z.at(k)
					if ok && (args.RecurrenceOverridesBefore != nil && !t.Before(before) || args.RecurrenceOverridesAfter != nil && t.Before(after)) {
						delete(ov, k)
					}
				}
			}
		}
		if args.ReduceParticipants {
			for k, p := range obj(js["participants"]) {
				pm := obj(p)
				if obj(pm["roles"])["owner"] == true || containsStr(idents, str(pm["calendarAddress"])) {
					continue
				}
				delete(obj(js["participants"]), k)
			}
		}
		return props(js, args.Properties)
	}
	out, notFound := []any{}, []string{}
	if args.IDs == nil {
		for _, e := range found {
			out = append(out, shape(e.full))
		}
	} else {
		for _, id := range *args.IDs {
			if js, ok := byID[c.resolveID(id)]; ok {
				out = append(out, shape(js))
			} else {
				notFound = append(notFound, id)
			}
		}
	}
	return map[string]any{"accountId": a.id(), "state": eventsState(list), "list": out, "notFound": notFound}, nil
}

func calendarEventChanges(c *call, raw json.RawMessage) (any, error) {
	var args changesArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	list, err := c.calendars(a)
	if err != nil {
		return nil, err
	}
	now := eventsState(list)
	epoch, seqs, ok := parseEventsState(args.SinceState)
	if !ok || len(list) > 0 && epoch != list[0].Coll.Epoch {
		return nil, errCannotCalc
	}
	current := map[string]bool{}
	for _, v := range list {
		current[v.Coll.ID] = true
	}
	for id := range seqs {
		if !current[id] {
			// A calendar is gone: which events were in it isn't kept.
			return nil, errCannotCalc
		}
	}
	resp := changesResponse{AccountID: a.id(), OldState: args.SinceState, NewState: now, Created: []string{}, Updated: []string{}, Destroyed: []string{}}
	st := c.h.o.Backend.Store()
	for _, v := range list {
		since := seqs[v.Coll.ID]
		changed, deleted, err := st.DAVObjectChanges(c.ctx, v.Coll, since)
		if errors.Is(err, storage.ErrInvalidSyncToken) {
			return nil, errCannotCalc
		} else if err != nil {
			return nil, err
		}
		for _, o := range changed {
			if o.Component != davobj.CompEvent {
				continue
			}
			if o.CreatedSeq > since {
				resp.Created = append(resp.Created, eventJID(o.ID))
			} else {
				resp.Updated = append(resp.Updated, eventJID(o.ID))
			}
		}
		for _, id := range deleted {
			resp.Destroyed = append(resp.Destroyed, eventJID(id))
		}
	}
	if args.MaxChanges != nil && *args.MaxChanges > 0 && len(resp.Created)+len(resp.Updated)+len(resp.Destroyed) > *args.MaxChanges {
		return nil, errCannotCalc
	}
	return resp, nil
}

type eventFilter struct {
	Operator    string        `json:"operator"`
	Conditions  []eventFilter `json:"conditions"`
	InCalendar  *string       `json:"inCalendar"`
	After       *string       `json:"after"`
	Before      *string       `json:"before"`
	Text        *string       `json:"text"`
	Title       *string       `json:"title"`
	Description *string       `json:"description"`
	Location    *string       `json:"location"`
	Owner       *string       `json:"owner"`
	Participant *string       `json:"participant"`
	UID         *string       `json:"uid"`
}

// hit is an event or an occurrence a query found.
type hit struct {
	e     anEvent
	id    string
	start time.Time
}

func eventText(js map[string]any, keys ...string) string {
	var sb strings.Builder
	for _, k := range keys {
		switch k {
		case "title", "description":
			sb.WriteString(strings.ToLower(str(js[k])) + " ")
		case "location":
			for _, l := range obj(js["locations"]) {
				sb.WriteString(strings.ToLower(str(obj(l)["name"])) + " ")
			}
			for _, l := range obj(js["virtualLocations"]) {
				sb.WriteString(strings.ToLower(str(obj(l)["name"])+" "+str(obj(l)["uri"])) + " ")
			}
		case "owner", "participant":
			for _, p := range obj(js["participants"]) {
				pm := obj(p)
				if k == "owner" && obj(pm["roles"])["owner"] != true {
					continue
				}
				sb.WriteString(strings.ToLower(str(pm["name"])+" "+str(pm["calendarAddress"])) + " ")
			}
		}
	}
	return sb.String()
}

func (f eventFilter) match(h hit, js map[string]any, zone *time.Location) bool {
	switch f.Operator {
	case "AND", "OR", "NOT":
		for _, c := range f.Conditions {
			m := c.match(h, js, zone)
			switch {
			case f.Operator == "AND" && !m, f.Operator == "NOT" && m:
				return false
			case f.Operator == "OR" && m:
				return true
			}
		}
		return f.Operator != "OR"
	case "":
	default:
		return false
	}
	has := func(text string, q *string) bool {
		return q == nil || strings.Contains(text, strings.ToLower(strings.TrimSpace(*q)))
	}
	if f.InCalendar != nil && calJID(h.e.view.Coll.ID) != *f.InCalendar {
		return false
	}
	if f.UID != nil && str(js["uid"]) != *f.UID {
		return false
	}
	if f.After != nil || f.Before != nil {
		s, e, ok := utcTimes(js, zone)
		if !ok {
			return false
		}
		if e.Equal(s) {
			e = s.Add(time.Second)
		}
		if f.After != nil {
			if t, err := time.ParseInLocation(localLayout, *f.After, zone); err == nil && !e.After(t) {
				return false
			}
		}
		if f.Before != nil {
			if t, err := time.ParseInLocation(localLayout, *f.Before, zone); err == nil && !s.Before(t) {
				return false
			}
		}
	}
	return has(eventText(js, "title", "description", "location", "participant"), f.Text) && has(eventText(js, "title"), f.Title) &&
		has(eventText(js, "description"), f.Description) && has(eventText(js, "location"), f.Location) &&
		has(eventText(js, "owner"), f.Owner) && has(eventText(js, "participant"), f.Participant)
}

func calendarEventQuery(c *call, raw json.RawMessage) (any, error) {
	var args struct {
		AccountID         string       `json:"accountId"`
		Filter            *eventFilter `json:"filter"`
		Sort              []cardSort   `json:"sort"`
		Position          int          `json:"position"`
		Anchor            *string      `json:"anchor"`
		AnchorOffset      int          `json:"anchorOffset"`
		Limit             *int         `json:"limit"`
		CalculateTotal    bool         `json:"calculateTotal"`
		ExpandRecurrences bool         `json:"expandRecurrences"`
		TimeZone          string       `json:"timeZone"`
	}
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	zone, err := loadZone(args.TimeZone)
	if err != nil {
		return nil, err
	}
	for _, s := range args.Sort {
		switch s.Property {
		case "start", "uid", "id", "created", "updated":
		default:
			return nil, &methodError{Type: "unsupportedSort", Description: "sorting by " + cut(s.Property, 50) + " is not supported"}
		}
	}
	// The range narrows what is read; floating times may be anywhere
	// within a day of it.
	var qs, qe time.Time
	if f := args.Filter; f != nil && f.Operator == "" {
		if f.After != nil {
			t, err := time.ParseInLocation(localLayout, *f.After, zone)
			if err != nil {
				return nil, errInvalidArgs("after is a date and time")
			}
			qs = t
		}
		if f.Before != nil {
			t, err := time.ParseInLocation(localLayout, *f.Before, zone)
			if err != nil {
				return nil, errInvalidArgs("before is a date and time")
			}
			qe = t
		}
	}
	if args.ExpandRecurrences {
		if qs.IsZero() || qe.IsZero() {
			return nil, errInvalidArgs("expandRecurrences needs a filter with after and before")
		}
		if qe.Sub(qs) > maxExpandDays*24*time.Hour {
			return nil, &methodError{Type: "expandDurationTooLarge", Description: "at most " + strconv.Itoa(maxExpandDays) + " days"}
		}
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	list, err := c.calendars(a)
	if err != nil {
		return nil, err
	}
	var start, end int64
	if !qs.IsZero() || !qe.IsZero() {
		start, end = davobj.NoStart, davobj.NoEnd
		if !qs.IsZero() {
			start = qs.Add(-26 * time.Hour).Unix()
		}
		if !qe.IsZero() {
			end = qe.Add(26 * time.Hour).Unix()
		}
	}
	all, err := c.events(a, list, nil, start, end)
	if err != nil {
		return nil, err
	}
	var hits []hit
	budget := expandBudget
	for _, e := range all {
		if !args.ExpandRecurrences || e.full["recurrenceRules"] == nil && len(obj(e.full["recurrenceOverrides"])) == 0 {
			h := hit{e: e, id: str(e.full["id"])}
			h.start, _, _ = utcTimes(e.full, zone)
			match := args.Filter == nil || args.Filter.match(h, e.full, zone)
			if match && e.full["recurrenceRules"] != nil && !args.ExpandRecurrences && (!qs.IsZero() || !qe.IsZero()) {
				// A series matches when one of its occurrences does.
				match = false
				b := 10_000
				from, to := qs, qe
				if from.IsZero() {
					from = time.Unix(start, 0)
				}
				if to.IsZero() {
					to = from.AddDate(100, 0, 0)
				}
				if insts, _ := davobj.Instances(e.cal, from, to, &b); len(insts) > 0 {
					match = true
				}
			}
			if match {
				hits = append(hits, h)
			}
			continue
		}
		insts, ok := davobj.Instances(e.cal, qs.Add(-14*time.Hour), qe.Add(14*time.Hour), &budget)
		if !ok {
			return nil, &methodError{Type: "cannotCalculateOccurrences", Description: "too many occurrences in this range"}
		}
		z, _ := zoneOfJS(e.full)
		for _, in := range insts {
			js := e.full
			id := str(e.full["id"])
			if in.Recurring {
				p := ical.NewProp(ical.PropRecurrenceID)
				p.Value = in.RecurrenceID
				if len(in.RecurrenceID) == len(icalDate) {
					p.Params.Set(ical.ParamValue, "DATE")
				}
				t, _, _, err := davobj.ParseTime(ical.NewCalendar(), p)
				if err != nil {
					continue
				}
				key := z.local(t)
				inst, ok := instance(e, key)
				if !ok {
					continue
				}
				js, id = inst, str(inst["id"])
			}
			h := hit{e: e, id: id}
			h.start, _, _ = utcTimes(js, zone)
			if args.Filter == nil || args.Filter.match(h, js, zone) {
				hits = append(hits, h)
			}
		}
	}
	key := func(h hit, prop string) string {
		switch prop {
		case "start":
			return strconv.FormatInt(h.start.Unix()+1<<40, 36)
		case "uid":
			return str(h.e.full["uid"])
		case "id":
			return h.id
		case "created":
			return strconv.FormatInt(h.e.obj.CreatedSeq, 36) + h.e.obj.ID
		case "updated":
			return str(h.e.full["updated"])
		}
		return ""
	}
	sort.SliceStable(hits, func(i, j int) bool {
		for _, s := range args.Sort {
			ki, kj := key(hits[i], s.Property), key(hits[j], s.Property)
			if ki == kj {
				continue
			}
			if s.IsAscending != nil && !*s.IsAscending {
				return ki > kj
			}
			return ki < kj
		}
		return hits[i].id < hits[j].id
	})
	ids := make([]string, len(hits))
	for i, h := range hits {
		ids[i] = h.id
	}
	pos := args.Position
	if args.Anchor != nil {
		found := -1
		for i, id := range ids {
			if id == *args.Anchor {
				found = i
			}
		}
		if found < 0 {
			return nil, &methodError{Type: "anchorNotFound"}
		}
		pos = max(found+args.AnchorOffset, 0)
	} else if pos < 0 {
		pos = max(len(ids)+pos, 0)
	}
	pos = min(pos, len(ids))
	limit := maxQueryLimit
	if args.Limit != nil && *args.Limit >= 0 {
		limit = min(*args.Limit, maxQueryLimit)
	}
	end2 := min(pos+limit, len(ids))
	out := map[string]any{"accountId": a.id(), "queryState": eventsState(list), "canCalculateChanges": false,
		"position": pos, "ids": ids[pos:end2]}
	if args.CalculateTotal {
		out["total"] = len(ids)
	}
	if args.Limit != nil && *args.Limit > limit {
		out["limit"] = limit
	}
	return out, nil
}

// ---- writing events ----

// jmapOnly are the properties of a CalendarEvent that are not JSCalendar
// (written by the server or with one value only).
var jmapOnly = map[string]any{"id": nil, "calendarIds": nil, "isDraft": false, "isOrigin": nil, "useDefaultAlerts": false,
	"mayInviteSelf": false, "mayInviteOthers": false, "hideAttendees": false, "baseEventId": nil, "utcStart": nil, "utcEnd": nil}

// strip removes the JMAP properties of a CalendarEvent; it returns the one
// set to a value this server doesn't keep.
func strip(js map[string]any, created bool) string {
	for k, only := range jmapOnly {
		v, ok := js[k]
		if !ok {
			continue
		}
		delete(js, k)
		switch k {
		case "id", "calendarIds", "isOrigin", "baseEventId":
			if created && k != "calendarIds" && v != nil {
				return k
			}
		case "utcStart", "utcEnd":
			if v != nil {
				return k
			}
		default:
			if v != only {
				return k
			}
		}
	}
	return ""
}

// targetCalendar reads calendarIds: exactly one calendar of the account
// that may be written.
func targetCalendar(c *call, list []dav.View, v any) (dav.View, *setError) {
	ids := obj(v)
	if len(ids) != 1 {
		return dav.View{}, invalidProps("an event is in exactly one calendar", "calendarIds")
	}
	for id, on := range ids {
		i := indexOfCalendar(list, c.resolveID(id))
		if on != true || i < 0 {
			return dav.View{}, invalidProps("there is no such calendar", "calendarIds")
		}
		if !mayWrite(list[i]) {
			return dav.View{}, forbidden("This calendar may only be read.")
		}
		return list[i], nil
	}
	return dav.View{}, invalidProps("an event is in exactly one calendar", "calendarIds")
}

var eventNameRe = cardNameRe

func (c *call) eventError(v dav.View, err error) *setError {
	if why, later, ok := dav.Refusal(err); ok {
		if later {
			return &setError{Type: "rateLimit", Description: why}
		}
		return forbidden(why)
	}
	var inv *davobj.Error
	var uc *storage.UIDConflictError
	switch {
	case errors.As(err, &inv):
		return invalidProps("the event can't be stored: " + cut(inv.Msg, 200))
	case errors.As(err, &uc):
		se := &setError{Type: "alreadyExists", Description: "Another event of the calendar has this uid."}
		if o, err := c.h.o.Backend.Store().DAVObject(c.ctx, v.Coll, uc.Name); err == nil {
			return &setError{Type: se.Type, Description: se.Description, ExistingID: eventJID(o.ID)}
		}
		return se
	case errors.Is(err, dav.ErrForbidden):
		return forbidden("This calendar may only be read.")
	case errors.Is(err, storage.ErrSchedBody):
		return invalidProps("This change is too large to be passed on to the other people's calendars.")
	case errors.Is(err, storage.ErrTooManySchedJobs):
		return &setError{Type: "rateLimit", Description: "Too many calendar changes are still waiting to reach the other people's calendars. Try again in a minute."}
	case errors.Is(err, storage.ErrOverQuota):
		return &setError{Type: "overQuota", Description: "The mailbox is full."}
	case errors.Is(err, storage.ErrTooManyObjects):
		return &setError{Type: "overQuota", Description: "The calendar holds as many events as it can."}
	case errors.Is(err, storage.ErrPrecondition):
		return &setError{Type: "stateMismatch", Description: "The event was changed meanwhile."}
	case errors.Is(err, storage.ErrNoObject), errors.Is(err, storage.ErrNoCollection):
		return notFound()
	}
	return nil
}

func calendarEventSet(c *call, raw json.RawMessage) (any, error) {
	var args struct {
		setArgs
		SendSchedulingMessages bool `json:"sendSchedulingMessages"`
	}
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	if err := args.check(); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	list, err := c.calendars(a)
	if err != nil {
		return nil, err
	}
	old := eventsState(list)
	if args.IfInState != nil && *args.IfInState != old {
		return nil, &methodError{Type: "stateMismatch"}
	}
	r := newSetResponse(a.id(), old)
	be := c.h.o.Calendars
	send := args.SendSchedulingMessages
	now := c.h.o.Now()
	defaultCal := -1
	for i, v := range list {
		if isDefaultCalendar(v) || defaultCal < 0 && mayWrite(v) {
			defaultCal = i
		}
	}

	for cid, rawEvent := range args.Create {
		var js map[string]any
		if err := json.Unmarshal(rawEvent, &js); err != nil || js == nil {
			r.NotCreated[cid] = invalidProps("the event is not a JSON object")
			continue
		}
		var v dav.View
		if cv, ok := js["calendarIds"]; ok {
			var se *setError
			if v, se = targetCalendar(c, list, cv); se != nil {
				r.NotCreated[cid] = se
				continue
			}
		} else if defaultCal >= 0 && mayWrite(list[defaultCal]) {
			v = list[defaultCal]
		} else {
			r.NotCreated[cid] = forbidden("This account's calendars may only be read.")
			continue
		}
		if bad := strip(js, true); bad != "" {
			r.NotCreated[cid] = invalidProps(bad+" can't be set to this value", bad)
			continue
		}
		uid := str(js["uid"])
		if uid == "" {
			uid = newEventUID()
			js["uid"] = uid
		}
		if !davobj.ValidUID(uid) {
			r.NotCreated[cid] = invalidProps("the uid is not valid", "uid")
			continue
		}
		cal := newCalendar()
		if msg := writeEvent(cal, map[string]any{}, js, now); msg != "" {
			r.NotCreated[cid] = invalidProps(msg)
			continue
		}
		name := uid + ".ics"
		if !eventNameRe.MatchString(name) {
			name = newEventUID() + ".ics"
		}
		o, err := be.PutEvent(c.ctx, c.caller(), v, name, nil, sched.Encode(cal), send)
		if err != nil {
			if se := c.eventError(v, err); se != nil {
				r.NotCreated[cid] = se
				continue
			}
			return nil, err
		}
		id := eventJID(o.ID)
		c.created[cid] = id
		r.Created[cid] = map[string]any{"id": id, "uid": uid, "isOrigin": c.isOrigin(a, js), "isDraft": false}
	}

	var existing map[string]anEvent
	load := func() error {
		if existing != nil {
			return nil
		}
		all, err := c.events(a, list, nil, 0, 0)
		if err != nil {
			return err
		}
		existing = map[string]anEvent{}
		for _, e := range all {
			existing[eventJID(e.obj.ID)] = e
		}
		return nil
	}
	// store writes an event changed from e.js to cur into view to.
	store := func(e anEvent, cur map[string]any, to dav.View) (string, *setError, error) {
		if msg := writeEvent(e.cal, e.js, cur, now); msg != "" {
			return "", invalidProps(msg), nil
		}
		data := sched.Encode(e.cal)
		if to.Coll.ID == e.view.Coll.ID {
			_, err := be.PutEvent(c.ctx, c.caller(), to, e.obj.Name, &e.obj, data, send)
			if err != nil {
				if se := c.eventError(to, err); se != nil {
					return "", se, nil
				}
				return "", nil, err
			}
			return "", nil, nil
		}
		if to.Owner.StorageID != e.view.Owner.StorageID {
			return "", forbidden("An event moves only between calendars of the same mailbox."), nil
		}
		// Moving to another calendar: stored there, then removed here
		// (nothing is sent for the move itself). It gets the id of its
		// new place.
		moved, err := be.PutEvent(c.ctx, c.caller(), to, e.obj.Name, nil, data, send)
		if err == nil {
			err = be.DeleteEvent(c.ctx, c.caller(), e.view, e.obj, send)
		}
		if err != nil {
			if se := c.eventError(to, err); se != nil {
				return "", se, nil
			}
			return "", nil, err
		}
		return eventJID(moved.ID), nil, nil
	}

	for rawID, patch := range args.Update {
		if err := load(); err != nil {
			return nil, err
		}
		objID, key, ok := splitJID(c.resolveID(rawID))
		e, found := existing[eventJID(objID)]
		if !ok || !found {
			r.NotUpdated[rawID] = notFound()
			continue
		}
		if !mayWrite(e.view) {
			r.NotUpdated[rawID] = forbidden("This calendar may only be read.")
			continue
		}
		if key != "" {
			se, err := updateInstance(c, e, key, patch, store)
			if err != nil {
				return nil, err
			}
			if se != nil {
				r.NotUpdated[rawID] = se
				continue
			}
			r.Updated[rawID] = nil
			existing = nil // read again for the next change
			continue
		}
		cur := deepCopy(e.full)
		if bad := applyPatch(cur, patch); bad != "" {
			r.NotUpdated[rawID] = invalidProps("the change can't be applied", bad)
			continue
		}
		if str(cur["uid"]) != str(e.js["uid"]) {
			r.NotUpdated[rawID] = invalidProps("uid can't be changed", "uid")
			continue
		}
		for _, k := range []string{"id", "isOrigin"} {
			if !jsonEqual(cur[k], e.full[k]) {
				r.NotUpdated[rawID] = invalidProps(k+" can't be changed", k)
			}
		}
		if r.NotUpdated[rawID] != nil {
			continue
		}
		to, se := targetCalendar(c, list, cur["calendarIds"])
		if se != nil {
			r.NotUpdated[rawID] = se
			continue
		}
		if bad := strip(cur, false); bad != "" {
			r.NotUpdated[rawID] = invalidProps(bad+" can't be set to this value", bad)
			continue
		}
		newID, se, err := store(e, cur, to)
		if err != nil {
			return nil, err
		}
		if se != nil {
			r.NotUpdated[rawID] = se
			continue
		}
		if newID != "" {
			r.Updated[rawID] = map[string]any{"id": newID}
		} else {
			r.Updated[rawID] = nil
		}
		existing = nil
	}

	for _, rawID := range args.Destroy {
		if err := load(); err != nil {
			return nil, err
		}
		objID, key, ok := splitJID(c.resolveID(rawID))
		e, found := existing[eventJID(objID)]
		if !ok || !found {
			r.NotDestroyed[rawID] = notFound()
			continue
		}
		if !mayWrite(e.view) {
			r.NotDestroyed[rawID] = forbidden("This calendar may only be read.")
			continue
		}
		if key != "" {
			// One occurrence: left out of the series.
			cur := deepCopy(e.js)
			ov := obj(cur["recurrenceOverrides"])
			if ov == nil {
				ov = map[string]any{}
			}
			if _, ok := instance(e, key); !ok {
				r.NotDestroyed[rawID] = notFound()
				continue
			}
			if p, ok := ov[key]; ok && len(obj(p)) == 0 && cur["recurrenceRules"] == nil {
				delete(ov, key)
			} else {
				ov[key] = map[string]any{"excluded": true}
			}
			cur["recurrenceOverrides"] = ov
			_, se, err := store(e, cur, e.view)
			if err != nil {
				return nil, err
			}
			if se != nil {
				r.NotDestroyed[rawID] = se
				continue
			}
			r.Destroyed = append(r.Destroyed, rawID)
			existing = nil
			continue
		}
		if err := be.DeleteEvent(c.ctx, c.caller(), e.view, e.obj, send); err != nil {
			if se := c.eventError(e.view, err); se != nil {
				r.NotDestroyed[rawID] = se
				continue
			}
			return nil, err
		}
		r.Destroyed = append(r.Destroyed, rawID)
		delete(existing, eventJID(objID))
	}

	after, err := c.calendars(a)
	if err != nil {
		return nil, err
	}
	r.NewState = eventsState(after)
	return r, nil
}

// updateInstance changes one occurrence of a series: the change becomes
// the occurrence's patch of the series.
func updateInstance(c *call, e anEvent, key string, patch map[string]json.RawMessage,
	store func(anEvent, map[string]any, dav.View) (string, *setError, error)) (*setError, error) {
	inst, ok := instance(e, key)
	if !ok {
		return notFound(), nil
	}
	cur := deepCopy(inst)
	if bad := applyPatch(cur, patch); bad != "" {
		return invalidProps("the change can't be applied", bad), nil
	}
	for _, k := range []string{"id", "uid", "baseEventId", "calendarIds", "recurrenceId", "recurrenceIdTimeZone", "recurrenceRules", "recurrenceOverrides", "isOrigin"} {
		if !jsonEqual(cur[k], inst[k]) {
			return invalidProps(k+" can't be changed for one occurrence", k), nil
		}
	}
	// The occurrence as the series gives it, without its own changes.
	plain := deepCopy(e.js)
	for _, k := range []string{"recurrenceRules", "recurrenceOverrides", "excludedRecurrenceRules"} {
		delete(plain, k)
	}
	plain["start"] = key
	for k := range jmapOnly {
		delete(cur, k)
	}
	for _, k := range []string{"recurrenceRules", "recurrenceOverrides", "recurrenceId", "recurrenceIdTimeZone"} {
		delete(cur, k)
	}
	p := diffPatch(norm(plain), norm(cur))
	series := deepCopy(e.js)
	ov := obj(series["recurrenceOverrides"])
	if ov == nil {
		ov = map[string]any{}
	}
	if len(p) == 0 {
		if was, ok := ov[key]; !ok || len(obj(was)) > 0 {
			delete(ov, key)
		}
	} else {
		ov[key] = p
	}
	if len(ov) > 0 {
		series["recurrenceOverrides"] = ov
	} else {
		delete(series, "recurrenceOverrides")
	}
	_, se, err := store(e, series, e.view)
	return se, err
}

// ---- participant identities ----

func identityJID(addr string) string {
	sum := sha256.Sum256([]byte(addr))
	return "i" + hex.EncodeToString(sum[:6])
}

func (c *call) participantIdentities(a account) []map[string]any {
	var out []map[string]any
	for _, addr := range sched.Addresses(c.s.dir, a.box) {
		out = append(out, map[string]any{"id": identityJID(addr), "name": a.box.DisplayName, "calendarAddress": "mailto:" + addr,
			"isDefault": addr == a.box.Address})
	}
	return out
}

func identitiesState(list []map[string]any) string {
	var sb strings.Builder
	for _, i := range list {
		sb.WriteString(str(i["id"]) + "\x00" + str(i["name"]) + "\x01")
	}
	return hashState(sb.String())
}

func participantIdentityGet(c *call, raw json.RawMessage) (any, error) {
	var args getArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	list := c.participantIdentities(a)
	out, notFound := []any{}, []string{}
	if args.IDs == nil {
		for _, i := range list {
			out = append(out, props(i, args.Properties))
		}
	} else {
		for _, id := range *args.IDs {
			found := false
			for _, i := range list {
				if i["id"] == id {
					out = append(out, props(i, args.Properties))
					found = true
				}
			}
			if !found {
				notFound = append(notFound, id)
			}
		}
	}
	return map[string]any{"accountId": a.id(), "state": identitiesState(list), "list": out, "notFound": notFound}, nil
}

func participantIdentityChanges(c *call, raw json.RawMessage) (any, error) {
	var args changesArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	now := identitiesState(c.participantIdentities(a))
	if args.SinceState != now {
		return nil, errCannotCalc
	}
	return changesResponse{AccountID: a.id(), OldState: now, NewState: now, Created: []string{}, Updated: []string{}, Destroyed: []string{}}, nil
}

func participantIdentitySet(c *call, raw json.RawMessage) (any, error) {
	var args setArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	if err := args.check(); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	state := identitiesState(c.participantIdentities(a))
	if args.IfInState != nil && *args.IfInState != state {
		return nil, &methodError{Type: "stateMismatch"}
	}
	r := newSetResponse(a.id(), state)
	r.NewState = state
	no := forbidden("The addresses one takes part in events as are those of the mailbox.")
	for cid := range args.Create {
		r.NotCreated[cid] = no
	}
	for id := range args.Update {
		r.NotUpdated[id] = no
	}
	for _, id := range args.Destroy {
		r.NotDestroyed[id] = no
	}
	return r, nil
}
