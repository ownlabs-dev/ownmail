package account

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-ical"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/dav"
	"github.com/ownlabs-dev/ownmail/internal/mail/davobj"
	"github.com/ownlabs-dev/ownmail/internal/mail/sched"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// The calendar in the browser (#31) reads here: the events of a time span
// from the mailbox's own calendars and those shared with it, with series
// expanded, and the busy times of people and rooms of the organisation.
// It writes through the mail service's calendar tree (package dav) with the
// area's session, so invitations, answers and bookings happen exactly as
// for calendar programs.

// Limits of one reading.
const (
	maxCalendarSpan     = 62 * 24 * time.Hour
	maxCalendarInstance = 5000
	maxBusyAddresses    = 20
	maxEventText        = 8 << 10
)

type calendarView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Color    string `json:"color"`
	Own      bool   `json:"own"`
	Writable bool   `json:"writable"`
	Owner    string `json:"owner"`
	// Href is the calendar's address in the calendar tree; events are
	// stored below it.
	Href string `json:"href"`
}

type personView struct {
	Email    string `json:"email"`
	Name     string `json:"name"`
	PartStat string `json:"partstat,omitempty"`
	Kind     string `json:"kind,omitempty"` // INDIVIDUAL, ROOM, RESOURCE, …
}

type eventView struct {
	Calendar     string       `json:"calendar"`
	Href         string       `json:"href"`
	ETag         string       `json:"etag"`
	UID          string       `json:"uid"`
	RecurrenceID string       `json:"recurrence_id"`
	Recurring    bool         `json:"recurring"`
	Summary      string       `json:"summary"`
	Location     string       `json:"location"`
	Description  string       `json:"description"`
	Start        string       `json:"start"`
	End          string       `json:"end"`
	AllDay       bool         `json:"all_day"`
	Status       string       `json:"status"`
	Rule         string       `json:"rule"`
	Organizer    *personView  `json:"organizer"`
	Attendees    []personView `json:"attendees"`
	// MyAnswer is the signed-in mailbox's answer when it is invited
	// (NEEDS-ACTION, ACCEPTED, TENTATIVE, DECLINED); "" otherwise.
	MyAnswer string `json:"my_answer"`
	// Editable: the mailbox may change the event itself (a calendar it
	// may write, and an event it organises or one without attendees).
	Editable bool `json:"editable"`
}

type calendarSource struct {
	view calendarView
	coll storage.DAVCollection
	// own are the addresses of the calendar's owner (to tell the answer
	// that is theirs).
	own []string
}

func (h *Handler) calendarSources(r *http.Request, s *session) ([]calendarSource, error) {
	return h.collectionSources(r, s, davobj.CompEvent)
}

// collectionSources lists the own calendars and those shared with the
// mailbox that take component comp (VEVENT, VTODO).
func (h *Handler) collectionSources(r *http.Request, s *session, comp string) ([]calendarSource, error) {
	st := h.opts.Backend.Store()
	dir := h.opts.Backend.Directory()
	if err := st.EnsureDefaultDAVCollections(r.Context(), s.mailbox.StorageID); err != nil {
		return nil, err
	}
	own, err := st.DAVCollections(r.Context(), s.mailbox.StorageID, davobj.Calendar)
	if err != nil {
		return nil, err
	}
	home := dav.Prefix + "calendars/" + url.PathEscape(s.mailbox.Address) + "/"
	me := sched.Addresses(dir, &s.mailbox)
	var out []calendarSource
	for _, c := range own {
		if len(c.Components) > 0 && !slices.Contains(c.Components, comp) {
			continue
		}
		name := c.DisplayName
		if name == "" {
			name = c.Name
		}
		out = append(out, calendarSource{view: calendarView{ID: "own-" + c.Name, Name: name, Color: c.Color, Own: true, Writable: true,
			Href: home + url.PathEscape(c.Name) + "/"}, coll: c, own: me})
	}
	received, err := st.ReceivedDAVShares(r.Context(), s.mailbox.StorageID)
	if err != nil {
		return nil, err
	}
	for _, sh := range received {
		c := sh.Collection
		if c.Kind != davobj.Calendar || !dir.MayShareCollection(sh.Owner, s.mailbox.StorageID) {
			continue
		}
		if len(c.Components) > 0 && !slices.Contains(c.Components, comp) {
			continue
		}
		owner, _ := dir.MailboxByStorageID(sh.Owner)
		share := sh.DAVShare
		v := dav.View{Owner: owner, Coll: c, Share: &share}
		out = append(out, calendarSource{view: calendarView{ID: "shared-" + sh.ID, Name: v.DisplayName(), Color: v.Color(),
			Writable: sh.Access == storage.ShareReadWrite, Owner: owner.Address,
			Href: home + url.PathEscape(dav.SharedPrefix+sh.ID) + "/"}, coll: c, own: sched.Addresses(dir, owner)})
	}
	return out, nil
}

// span reads ?start= and ?end= (RFC 3339), at most maxCalendarSpan apart.
func span(r *http.Request) (time.Time, time.Time, bool) {
	start, err1 := time.Parse(time.RFC3339, r.URL.Query().Get("start"))
	end, err2 := time.Parse(time.RFC3339, r.URL.Query().Get("end"))
	if err1 != nil || err2 != nil || !end.After(start) || end.Sub(start) > maxCalendarSpan {
		return time.Time{}, time.Time{}, false
	}
	return start.UTC(), end.UTC(), true
}

func (h *Handler) calendar(w http.ResponseWriter, r *http.Request, s *session) {
	start, end, ok := span(r)
	if !ok {
		writeCoded(w, http.StatusBadRequest, "calendar_span_invalid", "Choose a time span of at most two months.")
		return
	}
	sources, err := h.calendarSources(r, s)
	if err != nil {
		h.fail(w, err)
		return
	}
	st := h.opts.Backend.Store()
	out := struct {
		Calendars []calendarView `json:"calendars"`
		Events    []eventView    `json:"events"`
		// Incomplete: there were more occurrences than one reading shows.
		Incomplete bool `json:"incomplete"`
	}{Calendars: []calendarView{}, Events: []eventView{}}
	budget := maxCalendarInstance
	for _, src := range sources {
		out.Calendars = append(out.Calendars, src.view)
		objs, err := st.DAVObjects(r.Context(), src.coll, start.Unix(), end.Unix())
		if err != nil {
			h.fail(w, err)
			return
		}
		for _, o := range objs {
			if o.Component != davobj.CompEvent {
				continue
			}
			data, err := st.ReadDAVObject(o)
			if err != nil {
				continue
			}
			cal, err := davobj.DecodeCalendar(data)
			if err != nil {
				continue
			}
			list, complete := davobj.Instances(cal, start, end, &budget)
			for _, in := range list {
				out.Events = append(out.Events, eventOf(src, o, in))
			}
			if !complete {
				out.Incomplete = true
				break
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func propText(c *ical.Component, name string, max int) string {
	p := c.Props.Get(name)
	if p == nil {
		return ""
	}
	v, err := p.Text()
	if err != nil {
		v = p.Value
	}
	if len(v) > max {
		v = v[:max]
	}
	return strings.ToValidUTF8(v, "�")
}

func person(p *ical.Prop) personView {
	v := personView{Email: sched.Address(p.Value), Name: p.Params.Get(ical.ParamCommonName)}
	v.PartStat = strings.ToUpper(p.Params.Get(ical.ParamParticipationStatus))
	if v.PartStat == "" {
		v.PartStat = "NEEDS-ACTION"
	}
	v.Kind = strings.ToUpper(p.Params.Get(ical.ParamCalendarUserType))
	return v
}

func timeText(t time.Time, allDay bool) string {
	if allDay {
		return t.Format("2006-01-02")
	}
	return t.UTC().Format(time.RFC3339)
}

func eventOf(src calendarSource, o storage.DAVObject, in davobj.Instance) eventView {
	c := in.Comp
	v := eventView{Calendar: src.view.ID, Href: src.view.Href + url.PathEscape(o.Name), ETag: o.ETag(), UID: o.UID,
		RecurrenceID: in.RecurrenceID, Recurring: in.Recurring, Summary: propText(c, ical.PropSummary, 1000),
		Location: propText(c, ical.PropLocation, 1000), Description: propText(c, ical.PropDescription, maxEventText),
		Start: timeText(in.Start, in.AllDay), End: timeText(in.End, in.AllDay), AllDay: in.AllDay,
		Status: strings.ToUpper(propText(c, ical.PropStatus, 50)), Rule: propText(c, ical.PropRecurrenceRule, 500),
		Attendees: []personView{}}
	if p := c.Props.Get(ical.PropOrganizer); p != nil {
		org := person(p)
		org.PartStat = ""
		v.Organizer = &org
	}
	for i := range c.Props.Values(ical.PropAttendee) {
		p := c.Props.Values(ical.PropAttendee)[i]
		a := person(&p)
		v.Attendees = append(v.Attendees, a)
		if slices.Contains(src.own, a.Email) && (v.Organizer == nil || !slices.Contains(src.own, v.Organizer.Email)) {
			v.MyAnswer = a.PartStat
		}
	}
	organisesIt := v.Organizer == nil || slices.Contains(src.own, v.Organizer.Email)
	v.Editable = src.view.Writable && organisesIt
	if len(v.Attendees) > 50 {
		v.Attendees = v.Attendees[:50]
	}
	return v
}

// calendarBusy answers the busy times of people and rooms of the
// organisation (those who show them), for planning.
func (h *Handler) calendarBusy(w http.ResponseWriter, r *http.Request, s *session) {
	start, end, ok := span(r)
	if !ok {
		writeCoded(w, http.StatusBadRequest, "calendar_span_invalid", "Choose a time span of at most two months.")
		return
	}
	addrs := r.URL.Query()["address"]
	if len(addrs) == 0 || len(addrs) > maxBusyAddresses {
		writeCoded(w, http.StatusBadRequest, "calendar_busy_addresses", "Ask for the busy times of 1 to {max} people at once.", "max", "20")
		return
	}
	if !h.allowWrite(s.id, h.opts.Now()) {
		writeCoded(w, http.StatusTooManyRequests, "too_many_changes", "Too many changes in a short time. Wait a few minutes and try again.")
		return
	}
	start, end = sched.ClampRange(start, end)
	st := h.opts.Backend.Store()
	dir := h.opts.Backend.Directory()
	type busyView struct {
		Start     string `json:"start"`
		End       string `json:"end"`
		Tentative bool   `json:"tentative"`
	}
	type answer struct {
		Address string `json:"address"`
		// Known: the busy times are shown (a person or room of the
		// organisation who shows them).
		Known bool       `json:"known"`
		Busy  []busyView `json:"busy"`
	}
	out := struct {
		People []answer `json:"people"`
	}{People: []answer{}}
	budget := sched.NewBudget()
	seen := map[string]bool{}
	for _, raw := range addrs {
		addr := strings.ToLower(strings.TrimSpace(raw))
		if addr == "" || seen[addr] || !config.ValidAddress(addr) {
			continue
		}
		seen[addr] = true
		a := answer{Address: addr, Busy: []busyView{}}
		t, err := sched.ResolveFreeBusy(r.Context(), st, dir, &s.mailbox, addr)
		if err != nil {
			h.fail(w, err)
			return
		}
		if t.Mailbox != nil {
			periods, err := sched.Busy(r.Context(), st, dir, t.Mailbox, start, end, budget)
			if err == nil {
				a.Known = true
				for _, p := range periods {
					a.Busy = append(a.Busy, busyView{Start: p.Start.UTC().Format(time.RFC3339), End: p.End.UTC().Format(time.RFC3339), Tentative: p.Tentative})
				}
			}
		}
		out.People = append(out.People, a)
	}
	writeJSON(w, http.StatusOK, out)
}

// calendarRooms lists the rooms and equipment of the organisation.
func (h *Handler) calendarRooms(w http.ResponseWriter, r *http.Request, s *session) {
	dir := h.opts.Backend.Directory()
	org, ok := dir.OrganisationOf(s.mailbox.StorageID)
	type room struct {
		Address  string `json:"address"`
		Name     string `json:"name"`
		Kind     string `json:"kind"` // room or equipment
		Capacity int    `json:"capacity"`
	}
	out := struct {
		Rooms []room `json:"rooms"`
	}{Rooms: []room{}}
	if ok {
		for i := range dir.Config().Mailboxes {
			m := &dir.Config().Mailboxes[i]
			if !m.Resource() {
				continue
			}
			if o, ok := dir.OrganisationOf(m.StorageID); !ok || o != org {
				continue
			}
			x := room{Address: m.Address, Name: m.DisplayName, Kind: config.ResourceRoom}
			if m.Booking != nil {
				x.Kind, x.Capacity = m.Booking.Type, m.Booking.Capacity
			}
			out.Rooms = append(out.Rooms, x)
		}
	}
	slices.SortFunc(out.Rooms, func(a, b room) int { return strings.Compare(a.Name+a.Address, b.Name+b.Address) })
	writeJSON(w, http.StatusOK, out)
}
