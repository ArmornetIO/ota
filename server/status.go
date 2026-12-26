package server

import (
	"context"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/policy"
)

// ClientStatus is where one client stands, for a host's console.
type ClientStatus struct {
	ClientID string `json:"client_id"`
	// Client is nil for a client that never checked.
	Client *ClientRecord `json:"client,omitempty"`
	// Offered is what a check would get now.
	Offered string `json:"offered,omitempty"`
	// Waiting is a version on the client's track held back by its install mode.
	Waiting string `json:"waiting,omitempty"`
	// NeedsDowngradeOffer: pinned below what it runs, and no offer marked
	// downgrade exists for the pin yet.
	NeedsDowngradeOffer bool             `json:"needs_downgrade_offer,omitempty"`
	Policy              policy.Effective `json:"policy"`
}

// Statuses reports where each client stands, in the order given, by asking
// what a check from it would get now.
func (s *Server) Statuses(ctx context.Context, program string, clientIDs []string) ([]ClientStatus, error) {
	recs, err := s.opts.Store.ClientsByID(ctx, program, clientIDs)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]ClientRecord, len(recs))
	for _, r := range recs {
		byID[r.ClientID] = r
	}
	out := make([]ClientStatus, 0, len(clientIDs))
	for _, id := range clientIDs {
		st, err := s.status(ctx, program, id, byID)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

func (s *Server) status(ctx context.Context, program, id string, byID map[string]ClientRecord) (ClientStatus, error) {
	st := ClientStatus{ClientID: id}
	if r, ok := byID[id]; ok {
		st.Client = &r
	}
	d, err := s.decide(ctx, asChecked(program, id, st.Client))
	if err != nil {
		return ClientStatus{}, err
	}
	if d.offer != nil {
		st.Offered = d.version
	}
	st.Waiting, st.NeedsDowngradeOffer, st.Policy = d.waiting, d.needsDowngrade, d.policy
	return st, nil
}

// asChecked is the check a client last made, rebuilt from its record; a
// client that never checked is taken to claim stable.
func asChecked(program, id string, r *ClientRecord) ota.CheckRequest {
	req := ota.CheckRequest{Program: program, ClientID: id, Channel: string(policy.Stable)}
	if r != nil {
		req.RunningVersion = r.RunningVersion
		if r.Channel != "" {
			req.Channel = r.Channel
		}
	}
	return req
}
