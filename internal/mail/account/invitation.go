package account

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"

	"github.com/ownlabs-dev/ownmail/internal/mail/davobj"
	"github.com/ownlabs-dev/ownmail/internal/mail/sched"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// An invitation that came by mail (iMIP, RFC 6047): the webmail sends the
// calendar part of the message here and gets back what it says, whether it
// is in one of the mailbox's calendars already, and where a new one goes.
// Answering is then a change of the calendar entry through /dav/, so the
// server's scheduling sends the answer as for calendar programs.

// maxInvitation bounds the calendar part read (invitations are small; a
// larger one is shown as a plain attachment).
const maxInvitation = 1 << 20

type invitationView struct {
	// Method is the iTIP method (REQUEST, CANCEL, …), upper case; "" when
	// the part has none (a plain calendar file).
	Method   string `json:"method"`
	UID      string `json:"uid"`
	Sequence int    `json:"sequence"`
	// Event is the first occurrence (with its rule when it repeats).
	Event eventView `json:"event"`
	// Me is the mailbox's own address among the attendees ("" when it
	// isn't invited by one of them), Organizer whether it organises it.
	Me        string `json:"me"`
	Organizer bool   `json:"organizer"`
	// Existing is the entry with the same UID in one of the mailbox's
	// calendars, if any.
	Existing *invitationEntry `json:"existing"`
	// Target is the calendar (its address in the calendar tree) a new
	// entry goes into: the mailbox's own default calendar.
	Target string `json:"target"`
}

type invitationEntry struct {
	Calendar string `json:"calendar"`
	Href     string `json:"href"`
	ETag     string `json:"etag"`
	Sequence int    `json:"sequence"`
	MyAnswer string `json:"my_answer"`
	// Cancelled: the stored entry is cancelled already.
	Cancelled bool `json:"cancelled"`
}

func sequenceOf(cal *ical.Calendar) int {
	n := 0
	for _, c := range cal.Children {
		if c.Name != davobj.CompEvent {
			continue
		}
		if p := c.Props.Get(ical.PropSequence); p != nil {
			if v, err := strconv.Atoi(strings.TrimSpace(p.Value)); err == nil && v > n {
				n = v
			}
		}
	}
	return n
}

func uidOf(cal *ical.Calendar) string {
	for _, c := range cal.Children {
		if c.Name == davobj.CompEvent {
			return propText(c, ical.PropUID, 255)
		}
	}
	return ""
}

func (h *Handler) calendarInvitation(w http.ResponseWriter, r *http.Request, s *session) {
	// The calendar part as text, in JSON ({"ics": "…"}); escaping can
	// double its size.
	var body struct {
		ICS string `json:"ics"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2*maxInvitation))
	if err == nil {
		err = json.Unmarshal(raw, &body)
	} else {
		writeCoded(w, http.StatusRequestEntityTooLarge, "invitation_too_large", "This invitation is too large to show.")
		return
	}
	if len(body.ICS) > maxInvitation {
		writeCoded(w, http.StatusRequestEntityTooLarge, "invitation_too_large", "This invitation is too large to show.")
		return
	}
	var cal *ical.Calendar
	if err == nil {
		cal, err = davobj.DecodeCalendar([]byte(body.ICS))
	}
	uid := ""
	if err == nil {
		uid = uidOf(cal)
	}
	if err != nil || uid == "" {
		writeCoded(w, http.StatusUnprocessableEntity, "invitation_unreadable", "This invitation can't be read.")
		return
	}
	// The first occurrence: among the first few looked at, the earliest.
	budget := 200
	list, _ := davobj.Instances(cal, time.Unix(0, 0), time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC), &budget)
	if len(list) == 0 {
		writeCoded(w, http.StatusUnprocessableEntity, "invitation_unreadable", "This invitation can't be read.")
		return
	}
	first := list[0]
	for _, in := range list[1:] {
		if in.Start.Before(first.Start) {
			first = in
		}
	}
	dir := h.opts.Backend.Directory()
	own := sched.Addresses(dir, &s.mailbox)
	src := calendarSource{own: own, me: own}
	out := invitationView{Method: strings.ToUpper(strings.TrimSpace(propText(cal.Component, ical.PropMethod, 20))), UID: uid,
		Sequence: sequenceOf(cal), Event: eventOf(src, storage.DAVObject{UID: uid}, first)}
	out.Event.Href, out.Event.ETag, out.Event.Calendar, out.Event.Editable = "", "", "", false
	if first.Recurring && out.Event.Rule == "" {
		// An override came first: the rule is the series'.
		for _, c := range cal.Children {
			if c.Name == davobj.CompEvent && c.Props.Get(ical.PropRecurrenceID) == nil {
				out.Event.Rule = propText(c, ical.PropRecurrenceRule, 500)
			}
		}
	}
	if org := out.Event.Organizer; org != nil && slices.Contains(own, org.Email) {
		out.Organizer = true
	}
	for _, c := range cal.Children {
		if c.Name != davobj.CompEvent || out.Me != "" {
			continue
		}
		for _, p := range c.Props.Values(ical.PropAttendee) {
			if a := sched.Address(p.Value); slices.Contains(own, a) {
				out.Me = a
				break
			}
		}
	}

	sources, err := h.calendarSources(r, s)
	if err != nil {
		h.fail(w, err)
		return
	}
	for _, src := range sources {
		if src.view.Own && out.Target == "" && src.view.Writable {
			out.Target = src.view.Href
		}
	}
	// The default calendar first, when there is one.
	for _, src := range sources {
		if src.view.ID == "own-"+storage.DefaultCalendar {
			out.Target = src.view.Href
		}
	}
	st := h.opts.Backend.Store()
	found, err := st.DAVObjectsByUID(r.Context(), s.mailbox.StorageID, uid)
	if err != nil {
		h.fail(w, err)
		return
	}
	for _, o := range found {
		i := slices.IndexFunc(sources, func(c calendarSource) bool { return c.coll.ID == o.CollectionID })
		if i < 0 {
			continue
		}
		src := sources[i]
		e := &invitationEntry{Calendar: src.view.ID, Href: src.view.Href + url.PathEscape(o.Name), ETag: o.ETag()}
		if data, err := st.ReadDAVObject(o); err == nil {
			if stored, err := davobj.DecodeCalendar(data); err == nil {
				e.Sequence = sequenceOf(stored)
				e.Cancelled = sched.Cancelled(stored)
				for _, c := range stored.Children {
					if c.Name != davobj.CompEvent || c.Props.Get(ical.PropRecurrenceID) != nil {
						continue
					}
					for _, p := range c.Props.Values(ical.PropAttendee) {
						if slices.Contains(own, sched.Address(p.Value)) {
							e.MyAnswer = person(&p).PartStat
						}
					}
				}
			}
		}
		out.Existing = e
		break
	}
	writeJSON(w, http.StatusOK, out)
}
