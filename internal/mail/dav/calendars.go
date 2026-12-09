package dav

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/davobj"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// Calendars for other protocols (JMAP for Calendars): the same views,
// rights and scheduling as a CalDAV client of the signed-in mailbox gets,
// without HTTP. Whoever calls them has signed the mailbox in.

// Caller is the signed-in mailbox making a change, and the address it
// connects from (for the Received field of mail sent; "" when unknown).
type Caller struct {
	User *config.Mailbox
	IP   string
}

func (h *Handler) callerRequest(ctx context.Context, c Caller) *request {
	return &request{ctx: ctx, dir: h.opts.Backend.Directory(), st: h.opts.Backend.Store(), user: c.User, ip: c.IP}
}

// CalendarViews lists the calendars user sees in owner's mailbox: for its
// own mailbox, its own calendars and those shared with it (G4b); for a
// shared mailbox it holds rights on, that mailbox's calendars. Other
// mailboxes have none for user (as over CalDAV).
func (h *Handler) CalendarViews(ctx context.Context, user, owner *config.Mailbox) ([]View, error) {
	st := h.opts.Backend.Store()
	dir := h.opts.Backend.Directory()
	if err := st.EnsureDefaultDAVCollections(ctx, user.StorageID); err != nil {
		return nil, err
	}
	if owner.StorageID != user.StorageID {
		m, privs := teamOwner(dir, user, owner.StorageID)
		if m == nil {
			return nil, nil
		}
		if err := st.EnsureDefaultDAVCollections(ctx, m.StorageID); err != nil {
			return nil, err
		}
		colls, err := st.DAVCollections(ctx, m.StorageID, davobj.Calendar)
		if err != nil {
			return nil, err
		}
		out := make([]View, 0, len(colls))
		for _, c := range colls {
			out = append(out, View{Name: TeamName(m.StorageID, c.Name), Owner: m, Coll: c, Privs: privs, Team: true})
		}
		return out, nil
	}
	all, err := h.opts.Authorizer.List(ctx, st, dir, user, davobj.Calendar)
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, v := range all {
		if !v.Team {
			out = append(out, v)
		}
	}
	return out, nil
}

// object is the resource of an object name in a view.
func objectIn(v View, name string, obj *storage.DAVObject) *resource {
	cpath := collectionPath(v.Owner, davobj.Calendar, v.Name)
	vc := v
	return &resource{typ: resObject, owner: v.Owner, kind: davobj.Calendar, privs: v.Privs, coll: &vc.Coll, view: &vc,
		name: name, obj: obj, exists: obj != nil, cpath: cpath, path: cpath + name}
}

// ErrForbidden: the view does not allow the change.
var ErrForbidden = errors.New("not allowed in this calendar")

// PutEvent stores the calendar object data under name in the calendar of
// v (old: the object there now, nil for a new one; it must still be the
// stored one, or storage.ErrPrecondition). With schedule, invitations,
// answers and bookings follow as for a CalDAV PUT. It returns the object
// as stored; the server may have changed it (SEQUENCE, SCHEDULE-STATUS,
// a room's answer).
func (h *Handler) PutEvent(ctx context.Context, c Caller, v View, name string, old *storage.DAVObject, data []byte, schedule bool) (storage.DAVObject, error) {
	if !v.Privs.Has(PrivWriteContent) || old == nil && !v.Privs.Has(PrivBind) {
		return storage.DAVObject{}, ErrForbidden
	}
	info, cal, err := davobj.ParseCalendar(data, v.Coll.Components)
	if err != nil {
		return storage.DAVObject{}, err
	}
	cond := storage.PutCondition{IfNoneMatch: []string{"*"}}
	if old != nil {
		cond = storage.PutCondition{IfMatch: []string{old.ETag()}}
	}
	rq := h.callerRequest(ctx, c)
	obj, _, _, _, err := h.storeObject(rq, objectIn(v, name, old), data, info, cal, cond, schedule)
	return obj, err
}

// DeleteEvent deletes the object o of the calendar of v; with schedule,
// cancellations and answers follow as for a CalDAV DELETE.
func (h *Handler) DeleteEvent(ctx context.Context, c Caller, v View, o storage.DAVObject, schedule bool) error {
	if !v.Privs.Has(PrivUnbind | PrivWriteContent) {
		return ErrForbidden
	}
	rq := h.callerRequest(ctx, c)
	return h.removeObject(rq, objectIn(v, o.Name, &o), storage.PutCondition{IfMatch: []string{o.ETag()}}, schedule, false)
}

// CalendarChange changes the properties of a calendar; nil fields stay.
// For a received share only the name and colour change, and only for the
// receiver.
type CalendarChange struct {
	Name, Color, Description *string
}

// ErrInvalidValue: a value of a CalendarChange or NewCalendar is not
// allowed.
var ErrInvalidValue = errors.New("invalid value")

// UpdateCalendar changes the properties of the calendar of v.
func (h *Handler) UpdateCalendar(ctx context.Context, c Caller, v View, ch CalendarChange) error {
	if !v.Privs.Has(PrivWriteProperties) {
		return ErrForbidden
	}
	if ch.Name != nil && !oneLine(*ch.Name, maxDisplayName) || ch.Color != nil && *ch.Color != "" && !colorRe.MatchString(*ch.Color) ||
		ch.Description != nil && (utf8.RuneCountInString(*ch.Description) > maxDescription || strings.ContainsRune(*ch.Description, 0)) {
		return ErrInvalidValue
	}
	st := h.opts.Backend.Store()
	if v.Share != nil {
		if ch.Description != nil {
			return ErrForbidden
		}
		return st.UpdateReceivedDAVShare(ctx, c.User.StorageID, v.Share.ID, ch.Name, ch.Color)
	}
	if ch.Name != nil && v.Team {
		n := strings.TrimSuffix(*ch.Name, v.ownerSuffix())
		ch.Name = &n
	}
	return st.UpdateDAVCollection(ctx, v.Owner.StorageID, v.Coll.ID, storage.DAVCollectionUpdate{DisplayName: ch.Name, Color: ch.Color, Description: ch.Description})
}

// CreateCalendar creates a calendar in user's own mailbox with a name of
// its own (the URL segment CalDAV programs see).
func (h *Handler) CreateCalendar(ctx context.Context, c Caller, name, color, description string) (storage.DAVCollection, error) {
	if !oneLine(name, maxDisplayName) || name == "" || color != "" && !colorRe.MatchString(color) ||
		utf8.RuneCountInString(description) > maxDescription || strings.ContainsRune(description, 0) {
		return storage.DAVCollection{}, ErrInvalidValue
	}
	st := h.opts.Backend.Store()
	for range 5 {
		segment := newSegment()
		coll, err := st.CreateDAVCollection(ctx, c.User.StorageID, storage.DAVCollection{Kind: davobj.Calendar, Name: segment,
			DisplayName: name, Color: color, Description: description})
		if errors.Is(err, storage.ErrCollectionExists) {
			continue
		}
		return coll, err
	}
	return storage.DAVCollection{}, storage.ErrCollectionExists
}

// DeleteCalendar deletes the calendar of v with its events (nothing is
// sent, as for a CalDAV DELETE of the collection); for a received share,
// only the share goes from the receiver's list.
func (h *Handler) DeleteCalendar(ctx context.Context, c Caller, v View) error {
	st := h.opts.Backend.Store()
	if v.Share != nil {
		return st.DeleteReceivedDAVShare(ctx, c.User.StorageID, v.Share.ID)
	}
	if !v.Privs.Has(PrivAll) {
		return ErrForbidden
	}
	return st.DeleteDAVCollection(ctx, v.Owner.StorageID, v.Coll.ID)
}

// Refusal is what to tell a person about a scheduling error of PutEvent,
// and whether to try again later; ok false for other errors.
func Refusal(err error) (why string, later, ok bool) {
	var bc *bookingConflict
	switch {
	case errors.Is(err, errTooManyAttendees):
		return "The event has more attendees than can be invited.", false, true
	case errors.Is(err, errResourceBooking):
		return "Bookings of a room or equipment come from the organiser's invitation; only accepting or declining them is possible here.", false, true
	case errors.As(err, &bc):
		return "This booking collides with another one and cannot be accepted. " + bc.why, false, true
	case errors.Is(err, errResourceBusy):
		return "The room or equipment is busy with another booking. Try again in a moment.", true, true
	}
	return "", false, false
}

// newSegment is a new calendar's URL segment.
func newSegment() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}
