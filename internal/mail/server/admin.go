package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/filter"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// handler serves the admin socket endpoints documented in
// internal/mail/config/api.go. The socket is reachable only by the panel's
// user (file permissions), so there is no authentication.
func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+config.PathLoad, s.handleLoad)
	mux.HandleFunc("GET "+config.PathStatus, s.handleStatus)
	mux.HandleFunc("GET "+config.PathEvents, s.handleEvents)
	mux.HandleFunc("POST "+config.PathMailbox+"{id}/unblock", s.handleUnblock)
	mux.HandleFunc("DELETE "+config.PathMailbox+"{id}", s.handleDelete)
	mux.HandleFunc("POST "+config.PathOutbound, s.handleOutbound)
	mux.HandleFunc("POST "+config.PathRelay, s.handleRelayCheck)
	mux.HandleFunc("POST "+config.PathSend, s.handleSend)
	mux.HandleFunc("GET "+config.PathTraffic, s.handleTraffic)
	mux.HandleFunc("GET "+config.PathTLSReports, s.handleTLSReports)
	mux.HandleFunc("POST "+config.PathListed, s.handleListed)
	mux.HandleFunc("GET "+config.PathReplies, s.handleCheckReplies)
	s.transferRoutes(mux)
	s.archiveRoutes(mux)
	s.filteredRoutes(mux)
	s.queueRoutes(mux)
	s.rulesRoutes(mux)
	return mux
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func (s *Server) internalError(w http.ResponseWriter, what string, err error) {
	s.log.Error("mail admin: "+what, "err", err)
	http.Error(w, what+" failed", http.StatusInternalServerError)
}

func (s *Server) handleLoad(w http.ResponseWriter, r *http.Request) {
	// Unknown fields are ignored on purpose: a newer panel may send fields
	// this service does not know yet.
	var cfg config.Config
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxConfigBytes)).Decode(&cfg); err != nil {
		// The decoder's message names a position or type, never content.
		http.Error(w, "invalid configuration: "+err.Error(), http.StatusBadRequest)
		return
	}
	err := s.Load(r.Context(), &cfg)
	var le *loadError
	switch {
	case errors.As(err, &le):
		http.Error(w, le.Error(), http.StatusBadRequest)
	case err != nil:
		s.internalError(w, "load", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	st, err := s.Status(r.Context())
	if err != nil {
		s.internalError(w, "status", err)
		return
	}
	writeJSON(w, st)
}

func (s *Server) handleTraffic(w http.ResponseWriter, r *http.Request) {
	t, err := s.store.Traffic(r.Context(), time.Now().Add(-storage.TrafficKeep))
	if err != nil {
		s.internalError(w, "traffic", err)
		return
	}
	writeJSON(w, t)
}

func (s *Server) handleTLSReports(w http.ResponseWriter, r *http.Request) {
	since := time.Now().Add(-config.TLSReportKeep)
	if v := r.URL.Query().Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			http.Error(w, "since must be a time (RFC 3339)", http.StatusBadRequest)
			return
		}
		since = t
	}
	list, err := s.store.TLSReports(r.Context(), since)
	if err != nil {
		s.internalError(w, "tls reports", err)
		return
	}
	writeJSON(w, list)
}

func (s *Server) handleListed(w http.ResponseWriter, r *http.Request) {
	var req config.ListedRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		http.Error(w, "invalid request: "+err.Error(), http.StatusBadRequest)
		return
	}
	if len(req.Addresses) == 0 || len(req.Addresses) > config.MaxListedAddresses {
		http.Error(w, fmt.Sprintf("give 1 to %d addresses", config.MaxListedAddresses), http.StatusBadRequest)
		return
	}
	var ips []netip.Addr
	for _, a := range req.Addresses {
		ip, err := netip.ParseAddr(a)
		if err != nil || !ip.IsGlobalUnicast() || ip.IsPrivate() {
			http.Error(w, fmt.Sprintf("%q is not a public address", a), http.StatusBadRequest)
			return
		}
		ips = append(ips, ip.Unmap())
	}
	var configured []string
	if d := s.Directory(); d != nil && d.Config() != nil {
		configured = d.Config().Filter.WithDefaults().Blocklists
	}
	writeJSON(w, s.filter.Listed(r.Context(), ips, filter.SenderZones(configured)))
}

func (s *Server) handleCheckReplies(w http.ResponseWriter, r *http.Request) {
	domain := r.URL.Query().Get("domain")
	if domain == "" {
		http.Error(w, "domain is missing", http.StatusBadRequest)
		return
	}
	list, err := s.store.CheckReplies(r.Context(), domain)
	if err != nil {
		s.internalError(w, "check replies", err)
		return
	}
	writeJSON(w, list)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	var after int64
	if a := r.URL.Query().Get("after"); a != "" {
		var err error
		if after, err = strconv.ParseInt(a, 10, 64); err != nil || after < 0 {
			http.Error(w, "after must be a non-negative number", http.StatusBadRequest)
			return
		}
	}
	ev, err := s.store.Events(r.Context(), after)
	if err != nil {
		s.internalError(w, "events", err)
		return
	}
	writeJSON(w, ev)
}

func (s *Server) handleUnblock(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !config.ValidStorageID(id) {
		http.Error(w, "invalid storage id", http.StatusBadRequest)
		return
	}
	was, err := s.store.Unblock(r.Context(), id)
	if err != nil {
		s.internalError(w, "unblock", err)
		return
	}
	_, configured := s.Directory().MailboxByStorageID(id)
	if !was && !configured {
		http.Error(w, "unknown mailbox", http.StatusNotFound)
		return
	}
	if was {
		s.log.Info("mail: mailbox unblocked", "storage_id", id)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !config.ValidStorageID(id) {
		http.Error(w, "invalid storage id", http.StatusBadRequest)
		return
	}
	// The panel removes a mailbox from the configuration before it asks
	// for its data to be deleted; a mailbox still configured keeps its
	// data. Holding loadMu keeps a load from adding it back meanwhile.
	s.loadMu.Lock()
	defer s.loadMu.Unlock()
	if _, ok := s.Directory().MailboxByStorageID(id); ok {
		http.Error(w, "the mailbox is still configured", http.StatusConflict)
		return
	}
	// Import jobs stop first, so none can write into the mailbox while or
	// after it is deleted.
	if err := s.imports.StopMailbox(r.Context(), id); err != nil {
		s.internalError(w, "delete", err)
		return
	}
	if err := s.store.DeleteMailbox(r.Context(), id); err != nil {
		s.internalError(w, "delete", err)
		return
	}
	s.log.Info("mail: mailbox data deleted", "storage_id", id)
	w.WriteHeader(http.StatusNoContent)
}

// handleRelayCheck connects to the relay in the body and signs in.
func (s *Server) handleRelayCheck(w http.ResponseWriter, r *http.Request) {
	var relay config.Relay
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&relay); err != nil {
		http.Error(w, "invalid relay: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := config.CheckRelay(&relay); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	res := config.RelayCheck{OK: true}
	if err := s.queue.CheckRelay(r.Context(), relay); err != nil {
		// The error names the relay's answer, never the password.
		res = config.RelayCheck{Error: err.Error()}
	}
	writeJSON(w, res)
}

func (s *Server) handleOutbound(w http.ResponseWriter, r *http.Request) {
	check := s.opts.Outbound
	if check == nil {
		check = checkOutbound
	}
	writeJSON(w, check(r.Context()))
}
