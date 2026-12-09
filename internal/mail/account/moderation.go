package account

import (
	"errors"
	"net/http"
	"slices"

	"github.com/ownlabs-dev/ownmail/internal/mail/msgtext"
	"github.com/ownlabs-dev/ownmail/internal/mail/smtpd"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// Moderated groups (#154): the person decides on the mail that waits for
// the groups they moderate (directory.Moderates). Other people's waiting
// mail answers like none.

// maxHeldText bounds the text of a waiting message shown to decide on it.
const maxHeldText = 20_000

type heldView struct {
	storage.Held
}

// moderation lists the messages waiting for the groups the person
// moderates, oldest first.
func (h *Handler) moderation(w http.ResponseWriter, r *http.Request, s *session) {
	groups := h.opts.Backend.Directory().Moderates(s.mailbox.StorageID)
	list, err := h.opts.Backend.Store().HeldMessages(r.Context(), groups)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := make([]heldView, 0, len(list))
	for _, m := range list {
		out = append(out, heldView{m})
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": groups, "messages": out})
}

// mayDecide opens the waiting message id when the person moderates its
// group; ok false has answered already.
func (h *Handler) mayDecide(w http.ResponseWriter, r *http.Request, s *session) (storage.Held, bool) {
	held, f, err := h.opts.Backend.Store().OpenHeld(r.Context(), r.PathValue("id"))
	if err == nil {
		f.Close()
	}
	if errors.Is(err, storage.ErrNotHeld) || err == nil && !slices.Contains(h.opts.Backend.Directory().Moderates(s.mailbox.StorageID), held.Group) {
		writeCoded(w, http.StatusNotFound, "held_gone", "This message no longer waits: someone decided on it already, or it was removed.")
		return storage.Held{}, false
	}
	if err != nil {
		h.fail(w, err)
		return storage.Held{}, false
	}
	return held, true
}

// heldMessage shows a waiting message's text, so the moderator can decide.
func (h *Handler) heldMessage(w http.ResponseWriter, r *http.Request, s *session) {
	held, ok := h.mayDecide(w, r, s)
	if !ok {
		return
	}
	_, f, err := h.opts.Backend.Store().OpenHeld(r.Context(), held.ID)
	if err != nil {
		h.fail(w, err)
		return
	}
	defer f.Close()
	x := msgtext.Extract(f, maxHeldText)
	writeJSON(w, http.StatusOK, map[string]any{"message": heldView{held}, "text": x.Body})
}

// releaseHeld lets a waiting message through to its group.
func (h *Handler) releaseHeld(w http.ResponseWriter, r *http.Request, s *session) {
	held, ok := h.mayDecide(w, r, s)
	if !ok {
		return
	}
	err := h.opts.Backend.ReleaseHeld(r.Context(), held.ID)
	if errors.Is(err, storage.ErrNotHeld) {
		writeCoded(w, http.StatusNotFound, "held_gone", "This message no longer waits: someone decided on it already, or it was removed.")
		return
	}
	if errors.Is(err, smtpd.ErrHeldMailboxFull) {
		writeCoded(w, http.StatusConflict, "held_mailbox_full", "A mailbox this address delivers to is full. The message keeps waiting: let it through again once there is room.")
		return
	}
	if errors.Is(err, smtpd.ErrGroupGone) {
		writeCoded(w, http.StatusConflict, "held_group_gone", "This address no longer delivers to anyone. The message keeps waiting until you discard it.")
		return
	}
	if err != nil {
		h.log.Error("account: let a held message through", "group", held.Group, "err", err)
		writeCoded(w, http.StatusInternalServerError, "held_failed", "The message could not be delivered to everyone the address delivers to.")
		return
	}
	h.log.Info("account: held message let through", "group", held.Group, "moderator", s.mailbox.Address)
	w.WriteHeader(http.StatusNoContent)
}

// discardHeld discards a waiting message; the sender is not told.
func (h *Handler) discardHeld(w http.ResponseWriter, r *http.Request, s *session) {
	held, ok := h.mayDecide(w, r, s)
	if !ok {
		return
	}
	if err := h.opts.Backend.Store().DropHeld(r.Context(), held.ID); err != nil && !errors.Is(err, storage.ErrNotHeld) {
		h.fail(w, err)
		return
	}
	h.log.Info("account: held message discarded", "group", held.Group, "moderator", s.mailbox.Address)
	w.WriteHeader(http.StatusNoContent)
}
