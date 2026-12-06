package jmap

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/signin"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// Push over EventSource (RFC 8620, 7.3): a StateChange event whenever the
// mail of an account changes, and pings to keep the connection open. A
// connection lasts at most eventLifetime; programs connect again.

const (
	eventLifetime = 30 * time.Minute
	eventDebounce = 200 * time.Millisecond
)

var pushTypes = []string{"Email", "Mailbox", "Thread", "EmailDelivery", "AddressBook", "ContactCard"}

// contactTypes are the push types of the contacts, with their own states.
var contactTypes = map[string]bool{"AddressBook": true, "ContactCard": true}

func (h *Handler) eventSource(w http.ResponseWriter, r *http.Request, s *session) {
	types := map[string]bool{}
	tv := queryValue(r.URL, "types")
	for _, t := range strings.Split(tv, ",") {
		if t == "*" || tv == "" {
			for _, x := range pushTypes {
				types[x] = true
			}
		} else {
			types[strings.TrimSpace(t)] = true
		}
	}
	closeAfter := queryValue(r.URL, "closeafter") == "state"
	ping := 0
	if p := queryValue(r.URL, "ping"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			problem(w, http.StatusBadRequest, "about:blank", "ping must be a number of seconds.")
			return
		}
		if n > 0 {
			ping = min(max(n, minPing), maxPing)
		}
	}
	sid := s.me.StorageID
	h.mu.Lock()
	if h.sources[sid] >= maxEventSources {
		h.mu.Unlock()
		problem(w, http.StatusTooManyRequests, "about:blank", "Too many open connections for this mailbox.")
		return
	}
	h.sources[sid]++
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		if h.sources[sid]--; h.sources[sid] <= 0 {
			delete(h.sources, sid)
		}
		h.mu.Unlock()
	}()

	rc := http.NewResponseController(w)
	hd := w.Header()
	hd.Set("Content-Type", "text/event-stream")
	hd.Set("Cache-Control", "no-cache")
	hd.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	store := h.o.Backend.Store()
	signal := make(chan struct{}, 1)
	accounts := h.accounts(s)
	for _, a := range accounts {
		cancel := store.Watch(a.sid(), func(storage.Change) {
			select {
			case signal <- struct{}{}:
			default:
			}
		})
		defer cancel()
	}
	sent := map[string]string{}
	send := func(event string, data any) bool {
		b, _ := json.Marshal(data)
		rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	stateChange := func() (bool, bool) {
		// Rights may have changed since the connection was made.
		dir := h.o.Backend.Directory()
		if !signin.Valid(dir, s.g) {
			return false, false
		}
		reach := map[string]bool{}
		for _, a := range h.accounts(&session{g: s.g, dir: dir, me: s.me}) {
			reach[a.id()] = true
		}
		changed := map[string]map[string]string{}
		for _, a := range accounts {
			if !reach[a.id()] {
				continue
			}
			m := map[string]string{}
			for t, v := range h.pushStates(r.Context(), a, types) {
				if sent[a.id()+"/"+t] != v {
					sent[a.id()+"/"+t] = v
					m[t] = v
				}
			}
			if len(m) > 0 {
				changed[a.id()] = m
			}
		}
		if len(changed) == 0 {
			return true, false
		}
		return send("state", map[string]any{"@type": "StateChange", "changed": changed}), true
	}
	if closeAfter {
		// Waiting for the next change: the current states are known.
		for _, a := range accounts {
			for t, v := range h.pushStates(r.Context(), a, types) {
				sent[a.id()+"/"+t] = v
			}
		}
		rc.Flush()
	} else if ok, _ := stateChange(); !ok {
		return
	}
	var pingC <-chan time.Time
	if ping > 0 {
		t := time.NewTicker(time.Duration(ping) * time.Second)
		defer t.Stop()
		pingC = t.C
	}
	end := time.NewTimer(eventLifetime)
	defer end.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-h.stopping:
			return
		case <-end.C:
			return
		case <-pingC:
			if !send("ping", map[string]int{"interval": ping}) {
				return
			}
		case <-signal:
			// Let a burst of changes settle into one event.
			select {
			case <-time.After(eventDebounce):
			case <-r.Context().Done():
				return
			}
			ok, didSend := stateChange()
			if !ok || (didSend && closeAfter) {
				return
			}
		}
	}
}

// pushStates are the current states of an account for the push types
// asked for: the mail types share the mailbox's state, the contacts have
// their own.
func (h *Handler) pushStates(ctx context.Context, a account, types map[string]bool) map[string]string {
	out := map[string]string{}
	if st, err := h.o.Backend.Store().MailStateOf(ctx, a.sid()); err == nil {
		v := mailState(st)
		for _, t := range pushTypes {
			if types[t] && !contactTypes[t] {
				out[t] = v
			}
		}
	}
	if types["AddressBook"] || types["ContactCard"] {
		if list, err := h.booksOf(ctx, a); err == nil {
			if types["AddressBook"] {
				out["AddressBook"] = booksState(list)
			}
			if types["ContactCard"] {
				out["ContactCard"] = cardsState(list)
			}
		}
	}
	return out
}
