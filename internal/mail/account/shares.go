package account

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/ownlabs-dev/ownmail/internal/mail/dav"
	"github.com/ownlabs-dev/ownmail/internal/mail/davobj"
	"github.com/ownlabs-dev/ownmail/internal/mail/directory"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// Sharing calendars and address books with mailboxes of the same
// organisation (G4b). Shares are the person's own data in mail.db: the
// panel neither stores nor changes them. Whether a share is in effect is
// checked again on every calendar or contacts request; here, shares that
// no longer fit are shown as not in effect.

// shareView is one mailbox a collection is shared with.
type shareView struct {
	// Address is "" when the mailbox no longer exists.
	Address     string `json:"address"`
	DisplayName string `json:"display_name"`
	Access      string `json:"access"`
	// Active is false when the share is not in effect (another
	// organisation, a shared or removed mailbox).
	Active bool `json:"active"`
}

func (h *Handler) shareViews(dir *directory.Directory, owner string, shares []storage.DAVShare) []shareView {
	out := []shareView{}
	for _, sh := range shares {
		v := shareView{Access: sh.Access, Active: dir.MayShareCollection(owner, sh.Receiver)}
		if m, ok := dir.MailboxByStorageID(sh.Receiver); ok {
			v.Address, v.DisplayName = m.Address, m.DisplayName
		}
		out = append(out, v)
	}
	return out
}

func (h *Handler) collectionShares(w http.ResponseWriter, r *http.Request, s *session) {
	c, ok := h.collectionOf(w, r, s)
	if !ok {
		return
	}
	h.writeShares(w, r, s, c)
}

func (h *Handler) writeShares(w http.ResponseWriter, r *http.Request, s *session, c storage.DAVCollection) {
	list, err := h.opts.Backend.Store().DAVShares(r.Context(), s.mailbox.StorageID, c.ID)
	if err != nil {
		h.fail(w, err)
		return
	}
	groups, err := h.opts.Backend.Store().DAVGroupShares(r.Context(), s.mailbox.StorageID, c.ID)
	if err != nil {
		h.fail(w, err)
		return
	}
	dir := h.opts.Backend.Directory()
	gv := []groupShareView{}
	for _, g := range groups {
		gv = append(gv, groupShareView{Address: g.Group, Access: g.Access, Active: h.groupOfOrganisation(dir, s, g.Group)})
	}
	writeJSON(w, http.StatusOK, struct {
		Shares []shareView      `json:"shares"`
		Groups []groupShareView `json:"groups"`
	}{h.shareViews(dir, s.mailbox.StorageID, list), gv})
}

// groupShareView is a forwarding address (a distribution group) a
// collection is shared with: everyone it delivers to gets it.
type groupShareView struct {
	Address string `json:"address"`
	Access  string `json:"access"`
	// Active is false when the group is gone or in another organisation.
	Active bool `json:"active"`
}

// groupOfOrganisation tells whether addr is a group of the person's
// organisation (not a catch-all).
func (h *Handler) groupOfOrganisation(dir *directory.Directory, s *session, addr string) bool {
	g, ok := dir.Group(addr)
	if !ok || g.Address != addr || strings.HasPrefix(g.Address, "*@") {
		return false
	}
	_, d, _ := strings.Cut(g.Address, "@")
	org, _ := dir.Organisation(d)
	own, _ := dir.OrganisationOf(s.mailbox.StorageID)
	return org != "" && org == own
}

func (h *Handler) setCollectionShares(w http.ResponseWriter, r *http.Request, s *session) {
	var in struct {
		Shares []struct {
			Address string `json:"address"`
			Access  string `json:"access"`
		} `json:"shares"`
	}
	if !decode(w, r, &in) {
		return
	}
	c, ok := h.collectionOf(w, r, s)
	if !ok {
		return
	}
	calendar := c.Kind == davobj.Calendar
	if len(in.Shares) > storage.MaxDAVSharesPerCollection {
		max := strconv.Itoa(storage.MaxDAVSharesPerCollection)
		if calendar {
			writeCoded(w, http.StatusBadRequest, "calendar_shares_max", "A calendar can be shared with at most {max} people.", "max", max)
		} else {
			writeCoded(w, http.StatusBadRequest, "address_book_shares_max", "An address book can be shared with at most {max} people.", "max", max)
		}
		return
	}
	st := h.opts.Backend.Store()
	have, err := st.DAVShares(r.Context(), s.mailbox.StorageID, c.ID)
	if err != nil {
		h.fail(w, err)
		return
	}
	dir := h.opts.Backend.Directory()
	ownOrg, _ := dir.OrganisationOf(s.mailbox.StorageID)
	noMailbox := func(addr string) {
		writeCoded(w, http.StatusBadRequest, "mailbox_unknown", "There is no mailbox {address} in your organisation.", "address", addr)
	}
	specs := []storage.DAVShareSpec{}
	groupSpecs := []storage.DAVGroupShare{}
	for _, x := range in.Shares {
		addr := directory.Normalize(x.Address)
		if _, isBox := dir.Mailbox(addr); !isBox && h.groupOfOrganisation(dir, s, addr) {
			// A forwarding address of the organisation: everyone it
			// delivers to gets the share.
			switch {
			case !storage.ValidShareAccess(x.Access):
				writeCoded(w, http.StatusBadRequest, "rights_needed", "Choose what {address} may do.", "address", addr)
				return
			case slices.ContainsFunc(groupSpecs, func(g storage.DAVGroupShare) bool { return g.Group == addr }):
				writeCoded(w, http.StatusBadRequest, "listed_twice", "{address} is listed twice.", "address", addr)
				return
			case len(groupSpecs) == storage.MaxDAVGroupShares:
				writeCoded(w, http.StatusBadRequest, "group_shares_max", "A calendar or address book can be shared with at most {max} forwarding addresses.", "max", strconv.Itoa(storage.MaxDAVGroupShares))
				return
			}
			groupSpecs = append(groupSpecs, storage.DAVGroupShare{Group: addr, Access: x.Access})
			continue
		}
		if addr == s.mailbox.Address {
			if calendar {
				writeCoded(w, http.StatusBadRequest, "calendar_share_self", "You can't share a calendar with yourself.")
			} else {
				writeCoded(w, http.StatusBadRequest, "address_book_share_self", "You can't share an address book with yourself.")
			}
			return
		}
		other, ok := dir.Mailbox(addr)
		var org string
		if ok {
			org, _ = dir.OrganisationOf(other.StorageID)
		}
		// Shares made before stay listable while they are not in
		// effect (SetDAVShares decides that again in its transaction);
		// anything else must be a person of the organisation. Mailboxes
		// outside it all get the same answer, so nothing about them shows.
		kept := ok && slices.ContainsFunc(have, func(sh storage.DAVShare) bool { return sh.Receiver == other.StorageID })
		switch {
		case !ok:
			noMailbox(addr)
			return
		case !kept && org != ownOrg:
			noMailbox(addr)
			return
		case !kept && other.NoSignIn():
			writeCoded(w, http.StatusBadRequest, "share_with_shared", "{address} is a shared mailbox; share with the people who use it instead.", "address", addr)
			return
		case !kept && !dir.MayShareCollection(s.mailbox.StorageID, other.StorageID):
			noMailbox(addr)
			return
		case !storage.ValidShareAccess(x.Access):
			writeCoded(w, http.StatusBadRequest, "rights_needed", "Choose what {address} may do.", "address", addr)
			return
		case slices.ContainsFunc(specs, func(sp storage.DAVShareSpec) bool { return sp.Receiver == other.StorageID }):
			writeCoded(w, http.StatusBadRequest, "listed_twice", "{address} is listed twice.", "address", addr)
			return
		}
		specs = append(specs, storage.DAVShareSpec{Receiver: other.StorageID, Access: x.Access})
	}
	err = st.SetDAVShares(r.Context(), s.mailbox.StorageID, c.ID, specs, dir.MayShareCollection)
	if err == nil {
		err = st.SetDAVGroupShares(r.Context(), s.mailbox.StorageID, c.ID, groupSpecs)
	}
	if err == nil {
		err = h.opts.Backend.SyncGroupShares(r.Context())
	}
	var tooMany *storage.TooManyReceivedError
	var mayNot *storage.MayNotReceiveError
	switch {
	case errors.As(err, &mayNot):
		// The list changed meanwhile (removed by someone else) and the
		// mailbox can no longer receive.
		addr := mayNot.Receiver
		if m, ok := dir.MailboxByStorageID(mayNot.Receiver); ok {
			addr = m.Address
		}
		noMailbox(addr)
		return
	case errors.As(err, &tooMany):
		addr := tooMany.Receiver
		if m, ok := dir.MailboxByStorageID(tooMany.Receiver); ok {
			addr = m.Address
		}
		writeCoded(w, http.StatusConflict, "shares_received_max", "{address} already has as many shared calendars and address books as there can be ({max}).", "address", addr, "max", strconv.Itoa(storage.MaxDAVSharesReceived))
		return
	case errors.Is(err, storage.ErrNoCollection):
		writeCoded(w, http.StatusNotFound, "collection_gone", "That calendar or address book doesn't exist (anymore).")
		return
	case err != nil:
		h.fail(w, err)
		return
	}
	h.writeShares(w, r, s, c)
}

// receivedView is a calendar or address book shared with the mailbox.
type receivedView struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// DisplayName is the name programs show, Name the owner's one.
	DisplayName      string `json:"display_name"`
	Name             string `json:"name"`
	Color            string `json:"color"`
	OwnerAddress     string `json:"owner_address"`
	OwnerDisplayName string `json:"owner_display_name"`
	Access           string `json:"access"`
	// FromGroup: shared with a forwarding address the person is in; it
	// stays while they are.
	FromGroup bool `json:"from_group"`
}

func (h *Handler) receivedCollections(w http.ResponseWriter, r *http.Request, s *session) {
	list, err := h.opts.Backend.Store().ReceivedDAVShares(r.Context(), s.mailbox.StorageID)
	if err != nil {
		h.fail(w, err)
		return
	}
	dir := h.opts.Backend.Directory()
	out := struct {
		Received []receivedView `json:"received"`
	}{Received: []receivedView{}}
	for _, sh := range list {
		// Shares not in effect are not shown to the receiver.
		if !dir.MayShareCollection(sh.Owner, s.mailbox.StorageID) {
			continue
		}
		owner, _ := dir.MailboxByStorageID(sh.Owner)
		share := sh.DAVShare
		v := dav.View{Owner: owner, Coll: sh.Collection, Share: &share}
		name := sh.Collection.DisplayName
		if name == "" {
			name = sh.Collection.Name
		}
		out.Received = append(out.Received, receivedView{ID: sh.ID, Kind: sh.Collection.Kind, DisplayName: v.DisplayName(), Name: name,
			Color: v.Color(), OwnerAddress: owner.Address, OwnerDisplayName: owner.DisplayName, Access: sh.Access, FromGroup: sh.FromGroup})
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) removeReceived(w http.ResponseWriter, r *http.Request, s *session) {
	err := h.opts.Backend.Store().DeleteReceivedDAVShare(r.Context(), s.mailbox.StorageID, r.PathValue("id"))
	if errors.Is(err, storage.ErrShareFromGroup) {
		writeCoded(w, http.StatusConflict, "share_from_group", "It is shared with a forwarding address you are in, so it stays while you are in it.")
		return
	}
	if errors.Is(err, storage.ErrNoShare) {
		writeCoded(w, http.StatusNotFound, "collection_not_shared", "That calendar or address book isn't shared with you (anymore).")
		return
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// sharePeople lists the mailboxes a calendar or address book may be
// shared with, for suggestions: the personal mailboxes of the person's
// organisation (what the directory address book shows anyway).
func (h *Handler) sharePeople(w http.ResponseWriter, r *http.Request, s *session) {
	dir := h.opts.Backend.Directory()
	type person struct {
		Address     string `json:"address"`
		DisplayName string `json:"display_name"`
	}
	out := struct {
		People []person `json:"people"`
	}{People: []person{}}
	for _, m := range dir.Config().Mailboxes {
		if dir.MayShareCollection(s.mailbox.StorageID, m.StorageID) {
			out.People = append(out.People, person{Address: m.Address, DisplayName: m.DisplayName})
		}
	}
	slices.SortFunc(out.People, func(a, b person) int { return strings.Compare(a.Address, b.Address) })
	writeJSON(w, http.StatusOK, out)
}

// sharesByCollection groups a mailbox's shares by collection id.
func sharesByCollection(list []storage.DAVShare) map[string][]storage.DAVShare {
	out := map[string][]storage.DAVShare{}
	for _, sh := range list {
		out[sh.CollectionID] = append(out[sh.CollectionID], sh)
	}
	return out
}
