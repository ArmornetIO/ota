package server

import (
	"context"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/policy"
)

// EffectivePolicy resolves a client's policy: its own, else its group's, else
// the server default.
func (s *Server) EffectivePolicy(ctx context.Context, program, clientID string) (policy.Effective, error) {
	cp, err := s.opts.Store.GetPolicy(ctx, program, policy.ClientScope(clientID))
	if err != nil {
		return policy.Effective{}, err
	}
	gp, err := s.groupPolicy(ctx, program, clientID)
	if err != nil {
		return policy.Effective{}, err
	}
	return policy.Resolve(cp, gp, s.opts.DefaultPolicy), nil
}

// groupPolicy is the stored policy of the client's group, or nil when the
// host names no group for it.
func (s *Server) groupPolicy(ctx context.Context, program, clientID string) (*policy.Policy, error) {
	if s.opts.GroupOf == nil {
		return nil, nil
	}
	g := s.opts.GroupOf(clientID)
	if g == "" {
		return nil, nil
	}
	return s.opts.Store.GetPolicy(ctx, program, policy.GroupScope(g))
}

// admits runs the install gate over a stored offer. Its bytes verified at
// ingest, so parsing them again here reads a trusted record.
func admits(e policy.Effective, o StoredOffer) bool {
	of, err := ota.ParseOffer(o.Signed.Offer)
	return err == nil && e.Admits(of)
}
