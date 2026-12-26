package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/policy"
)

// maxPolicyChanges bounds one history read.
const maxPolicyChanges = 500

// DefaultPolicy is the configured default every scope inherits from.
func (s *Server) DefaultPolicy() policy.Settings { return s.opts.DefaultPolicy }

// policy.Policy returns a scope's stored policy, or nil.
func (s *Server) Policy(ctx context.Context, program, scope string) (*policy.Policy, error) {
	return s.opts.Store.GetPolicy(ctx, program, scope)
}

// SetPolicy stores a scope's settings, keeping its approval, and records the
// change. A pin must name a version the publisher signed.
func (s *Server) SetPolicy(ctx context.Context, program, scope string, st policy.Settings, by string) (policy.Policy, error) {
	st.Version = strings.TrimPrefix(st.Version, "v")
	if err := s.checkSettings(program, scope, st); err != nil {
		return policy.Policy{}, err
	}
	if st.Track == policy.Pin {
		if err := s.CheckSignedVersion(ctx, program, st.Version); err != nil {
			return policy.Policy{}, err
		}
	}
	cur, err := s.opts.Store.GetPolicy(ctx, program, scope)
	if err != nil {
		return policy.Policy{}, err
	}
	p := policy.Policy{Program: program, Scope: scope, Settings: st, UpdatedBy: by, UpdatedAt: s.now()}
	var from policy.Settings
	if cur != nil {
		from, p.Approved = cur.Settings, cur.Approved
	}
	if err := s.opts.Store.PutPolicy(ctx, p); err != nil {
		return policy.Policy{}, err
	}
	s.changed(ctx, policy.Change{Program: program, Scope: scope, From: from, To: st, By: by})
	return p, nil
}

// ClearPolicy removes a scope's policy and approval, so it inherits again.
func (s *Server) ClearPolicy(ctx context.Context, program, scope, by string) error {
	if program == "" || !policy.ValidScope(scope) {
		return ErrInvalid
	}
	cur, err := s.opts.Store.GetPolicy(ctx, program, scope)
	if err != nil || cur == nil {
		return err
	}
	if err := s.opts.Store.DeletePolicy(ctx, program, scope); err != nil {
		return err
	}
	s.changed(ctx, policy.Change{Program: program, Scope: scope, From: cur.Settings, Cleared: true, By: by})
	return nil
}

// Approve is "Update now": version may install under the scope's security or
// manual install mode.
func (s *Server) Approve(ctx context.Context, program, scope, version, by string) error {
	version = strings.TrimPrefix(version, "v")
	if err := s.checkApproval(ctx, program, scope, version); err != nil {
		return err
	}
	p, err := s.opts.Store.GetPolicy(ctx, program, scope)
	if err != nil {
		return err
	}
	if p == nil {
		p = &policy.Policy{Program: program, Scope: scope}
	}
	p.Approved, p.UpdatedBy, p.UpdatedAt = version, by, s.now()
	if err := s.opts.Store.PutPolicy(ctx, *p); err != nil {
		return err
	}
	s.changed(ctx, policy.Change{Program: program, Scope: scope, Approved: version, By: by})
	return nil
}

// PolicyChanges lists the history of the given scopes, newest first.
func (s *Server) PolicyChanges(ctx context.Context, program string, scopes []string, limit int) ([]policy.Change, error) {
	if limit <= 0 || limit > maxPolicyChanges {
		limit = maxPolicyChanges
	}
	return s.opts.Store.PolicyChanges(ctx, program, scopes, limit)
}

func (s *Server) checkSettings(program, scope string, st policy.Settings) error {
	if program == "" || !policy.ValidScope(scope) {
		return ErrInvalid
	}
	if err := st.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	return nil
}

func (s *Server) checkApproval(ctx context.Context, program, scope, version string) error {
	if program == "" || !policy.ValidScope(scope) {
		return ErrInvalid
	}
	if _, err := ota.ParseVersion(version); err != nil {
		return ErrInvalid
	}
	return s.CheckSignedVersion(ctx, program, version)
}

// changed records a change and tells the scope's clients to check now. A
// failed record is logged, not returned: the policy itself is already stored,
// and refusing the save would misreport it.
func (s *Server) changed(ctx context.Context, c policy.Change) {
	var b [12]byte
	_, _ = rand.Read(b[:])
	c.ID, c.At = hex.EncodeToString(b[:]), s.now()
	if err := s.opts.Store.AddPolicyChange(ctx, c); err != nil {
		s.log.ErrorContext(ctx, "ota: record policy change", "scope", c.Scope, "err", err)
	}
	s.notify(ctx, c.Scope)
}

func (s *Server) notify(ctx context.Context, scope string) {
	if s.opts.Notify != nil {
		s.opts.Notify(ctx, scope)
	}
}
