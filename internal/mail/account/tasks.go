package account

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"

	"github.com/ownlabs-dev/ownmail/internal/mail/davobj"
)

// Tasks in the browser (#33): the tasks (VTODO) of the mailbox's own
// calendars and of those shared with it that take tasks, read here; they
// are written through the calendar tree (package dav) like events, so
// task programs (Apple Reminders, Thunderbird, tasks.org) see the same.

const maxTasks = 2000

type taskView struct {
	List        string `json:"list"`
	Href        string `json:"href"`
	ETag        string `json:"etag"`
	UID         string `json:"uid"`
	Summary     string `json:"summary"`
	Description string `json:"description"`
	// Due is YYYY-MM-DD for a day, RFC 3339 in UTC for a time, "" for none.
	Due       string `json:"due"`
	Done      bool   `json:"done"`
	Completed string `json:"completed"`
	// Priority is 1 (highest) to 9, 0 for none.
	Priority int  `json:"priority"`
	Repeats  bool `json:"repeats"`
}

func (h *Handler) tasks(w http.ResponseWriter, r *http.Request, s *session) {
	sources, err := h.collectionSources(r, s, davobj.CompToDo)
	if err != nil {
		h.fail(w, err)
		return
	}
	st := h.opts.Backend.Store()
	out := struct {
		Lists      []calendarView `json:"lists"`
		Tasks      []taskView     `json:"tasks"`
		Incomplete bool           `json:"incomplete"`
	}{Lists: []calendarView{}, Tasks: []taskView{}}
	for _, src := range sources {
		out.Lists = append(out.Lists, src.view)
		objs, err := st.DAVObjects(r.Context(), src.coll, 0, 0)
		if err != nil {
			h.fail(w, err)
			return
		}
		for _, o := range objs {
			if o.Component != davobj.CompToDo {
				continue
			}
			if len(out.Tasks) >= maxTasks {
				out.Incomplete = true
				break
			}
			data, err := st.ReadDAVObject(o)
			if err != nil {
				continue
			}
			cal, err := davobj.DecodeCalendar(data)
			if err != nil {
				continue
			}
			for _, c := range cal.Children {
				// The task itself; changed occurrences of a repeating task are
				// shown through it.
				if c.Name != ical.CompToDo || c.Props.Get(ical.PropRecurrenceID) != nil {
					continue
				}
				out.Tasks = append(out.Tasks, taskOf(src.view, o.Name, o.ETag(), o.UID, c))
				break
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func taskOf(list calendarView, name, etag, uid string, c *ical.Component) taskView {
	v := taskView{List: list.ID, Href: list.Href + url.PathEscape(name), ETag: etag, UID: uid,
		Summary: propText(c, ical.PropSummary, 1000), Description: propText(c, ical.PropDescription, maxEventText)}
	status := strings.ToUpper(propText(c, ical.PropStatus, 50))
	if p := c.Props.Get(ical.PropCompleted); p != nil {
		v.Done = true
		if t, err := p.DateTime(time.UTC); err == nil {
			v.Completed = t.UTC().Format(time.RFC3339)
		}
	}
	if status == "COMPLETED" {
		v.Done = true
	}
	if p := c.Props.Get(ical.PropDue); p != nil {
		if p.ValueType() == ical.ValueDate || len(p.Value) == 8 {
			if t, err := p.DateTime(time.UTC); err == nil {
				v.Due = t.Format("2006-01-02")
			}
		} else if t, err := p.DateTime(time.UTC); err == nil {
			v.Due = t.UTC().Format(time.RFC3339)
		}
	}
	if p := c.Props.Get(ical.PropPriority); p != nil {
		if n, err := strconv.Atoi(strings.TrimSpace(p.Value)); err == nil && n >= 0 && n <= 9 {
			v.Priority = n
		}
	}
	v.Repeats = c.Props.Get(ical.PropRecurrenceRule) != nil
	return v
}
