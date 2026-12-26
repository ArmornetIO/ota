package server

import (
	"context"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/policy"
)

// decision is what one check gets, and why.
type decision struct {
	// version is the version chosen before the install gate.
	version string
	channel string
	// offer is what to serve; nil serves nothing.
	offer          *StoredOffer
	waiting        string
	needsDowngrade bool
	policy         policy.Effective
}

// check is one client's request and the offers it is answered from.
type check struct {
	req     ota.CheckRequest
	channel string
	offers  offerSet
}

// candidate is the version a client's track points at, the channel its offer
// must admit, and whether it steps the client back.
type candidate struct {
	version   string
	channel   string
	downgrade bool
}

// decide answers one check: a host's Targeter, then a legacy pin, then the
// client's policy. A Targeter's Channel applies to clients whose policy sets
// no track.
func (s *Server) decide(ctx context.Context, req ota.CheckRequest) (decision, error) {
	set, err := s.offers(ctx, req.Program, s.now().UnixMilli())
	if err != nil {
		return decision{}, err
	}
	c := check{req: req, channel: req.Channel, offers: set}

	t, err := s.target(ctx, req)
	switch {
	case err != nil:
		return decision{}, err
	case t.Deny:
		return decision{channel: c.channel}, nil
	case t.Version != "":
		return c.exactly(t.Version), nil
	case t.Channel != "":
		c.channel = t.Channel
	}

	pin, err := s.opts.Store.GetPin(ctx, req.Program, req.ClientID)
	if err != nil {
		return decision{}, err
	}
	if pin != nil {
		return c.exactly(pin.Version), nil
	}
	return s.byPolicy(ctx, c)
}

// target is the host's Targeter's answer; the zero Target leaves the built-in
// rules to decide.
func (s *Server) target(ctx context.Context, req ota.CheckRequest) (Target, error) {
	if s.opts.Targeter == nil {
		return Target{}, nil
	}
	t, ok, err := s.opts.Targeter.Target(ctx, req)
	if !ok {
		return Target{}, err
	}
	return t, err
}

// byPolicy picks the candidate on the client's track and lets the install
// mode decide whether it is offered now or waits for an approval.
func (s *Server) byPolicy(ctx context.Context, c check) (decision, error) {
	eff, err := s.EffectivePolicy(ctx, c.req.Program, c.req.ClientID)
	if err != nil {
		return decision{}, err
	}
	rollouts, err := s.opts.Store.Rollouts(ctx, c.req.Program)
	if err != nil {
		return decision{}, err
	}
	cand := c.candidate(eff, rollouts)
	d := decision{version: cand.version, channel: cand.channel, policy: eff}
	if cand.version == "" || cand.version == c.req.RunningVersion {
		return d, nil
	}
	o := c.offers.find(cand.version, cand.channel, c.req.LastOfferIssuedAt, cand.want())
	switch {
	case o == nil:
		d.needsDowngrade = cand.downgrade && c.offers.find(cand.version, cand.channel, 0, isDowngrade) == nil
	// ponytail: the gate judges only the candidate, so a security fix that a
	// later non-security release superseded waits with it; offer the newest
	// security release in between if that ever matters.
	case admits(eff, *o):
		d.offer = o
	default:
		d.waiting = cand.version
	}
	return d, nil
}

// exactly serves one named version, whatever the rollouts say.
func (c check) exactly(version string) decision {
	d := decision{version: version, channel: c.channel}
	if version != c.req.RunningVersion {
		d.offer = c.offers.find(version, c.channel, c.req.LastOfferIssuedAt, nil)
	}
	return d
}

// candidate is where the client's track points.
func (c check) candidate(e policy.Effective, rollouts []Rollout) candidate {
	switch e.Track {
	case policy.Pin:
		return candidate{version: e.Version, channel: c.channel, downgrade: versionLess(e.Version, c.req.RunningVersion)}
	case policy.Beta:
		// Beta is stable until a beta newer than stable is rolling out.
		stable, beta := c.onRollout(rollouts, string(policy.Stable)), c.onRollout(rollouts, string(policy.Beta))
		if newer(beta.version, stable.version) {
			return beta
		}
		return stable
	case policy.Stable:
		return c.onRollout(rollouts, string(policy.Stable))
	}
	return c.onRollout(rollouts, c.channel)
}

// onRollout is the version channel's rollout gives this client, if any.
func (c check) onRollout(rollouts []Rollout, channel string) candidate {
	for _, r := range rollouts {
		if r.Channel == channel && r.State != RolloutHalted && Bucket(c.req.Program, channel, c.req.ClientID) < r.Percent {
			return candidate{version: r.Version, channel: channel}
		}
	}
	return candidate{channel: channel}
}

// want is the offer a candidate needs: one marked downgrade to step back.
func (cand candidate) want() func(StoredOffer) bool {
	if cand.downgrade {
		return isDowngrade
	}
	return nil
}

// newer reports a set version above b, or any version when b is unset.
func newer(a, b string) bool {
	return a != "" && (b == "" || versionLess(b, a))
}

// versionLess reports a < b; an unparsable version is never less or greater.
func versionLess(a, b string) bool {
	va, errA := ota.ParseVersion(a)
	vb, errB := ota.ParseVersion(b)
	return errA == nil && errB == nil && va.Compare(vb) < 0
}
