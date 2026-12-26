package server

import (
	"encoding/json"
	"github.com/ArmornetIO/ota/policy"
	"io"
	"net/http"
)

// adminActor is who the history records for an admin-API change; the API
// authorizes a caller but does not name one.
const adminActor = "admin"

func (s *Server) adminGetPolicy(w http.ResponseWriter, r *http.Request) {
	p, err := s.opts.Store.GetPolicy(r.Context(), r.URL.Query().Get("program"), r.PathValue("scope"))
	if err != nil {
		httpError(w, http.StatusInternalServerError, "could not load policy")
		return
	}
	if p == nil {
		httpError(w, http.StatusNotFound, "no policy for that scope")
		return
	}
	writeJSON(w, p)
}

func (s *Server) adminPutPolicy(w http.ResponseWriter, r *http.Request) {
	var st policy.Settings
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&st); err != nil {
		httpError(w, http.StatusBadRequest, "invalid policy")
		return
	}
	p, err := s.SetPolicy(r.Context(), r.URL.Query().Get("program"), r.PathValue("scope"), st, adminActor)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, p)
}

func (s *Server) adminDeletePolicy(w http.ResponseWriter, r *http.Request) {
	if err := s.ClearPolicy(r.Context(), r.URL.Query().Get("program"), r.PathValue("scope"), adminActor); err != nil {
		writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) adminApprove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		httpError(w, http.StatusBadRequest, "invalid approval")
		return
	}
	if err := s.Approve(r.Context(), r.URL.Query().Get("program"), r.PathValue("scope"), req.Version, adminActor); err != nil {
		writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) adminPolicyChanges(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var scopes []string
	if sc := q.Get("scope"); sc != "" {
		scopes = []string{sc}
	}
	cs, err := s.PolicyChanges(r.Context(), q.Get("program"), scopes, 0)
	if err != nil {
		httpError(w, http.StatusInternalServerError, "could not list policy changes")
		return
	}
	writeJSON(w, cs)
}
