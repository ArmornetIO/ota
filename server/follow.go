package server

import (
	"context"
	"slices"

	"github.com/ArmornetIO/ota"
)

// follow moves each followed channel the new offer lists to its version,
// when it is the most recently issued offer listing that channel and the
// channel's rollout is not halted.
func (s *Server) follow(ctx context.Context, o ota.Offer) error {
	channels := slices.DeleteFunc(slices.Clone(s.opts.FollowChannels), func(ch string) bool {
		return !slices.Contains(o.Channels, ch)
	})
	if len(channels) == 0 {
		return nil
	}
	rels, err := s.opts.Store.Releases(ctx, o.Program)
	if err != nil {
		return err
	}
	rollouts, err := s.opts.Store.Rollouts(ctx, o.Program)
	if err != nil {
		return err
	}
	for _, ch := range channels {
		if newerListing(rels, ch, o.IssuedAt) {
			continue
		}
		if err := s.moveRollout(ctx, rolloutOf(rollouts, o.Program, ch), o.SemVer().String()); err != nil {
			return err
		}
	}
	return nil
}

// moveRollout points ro at version for everyone, unless it is halted or
// already there.
func (s *Server) moveRollout(ctx context.Context, ro Rollout, version string) error {
	if ro.State == RolloutHalted || (ro.Version == version && ro.Percent == 100) {
		return nil
	}
	ro.Version, ro.Percent, ro.State, ro.UpdatedAt = version, 100, RolloutActive, s.now()
	ro.Reason = "follows the newest offer signed for " + ro.Channel
	if err := s.opts.Store.PutRollout(ctx, ro); err != nil {
		return err
	}
	s.log.InfoContext(ctx, "ota: rollout follows release", "program", ro.Program, "channel", ro.Channel, "version", version)
	return nil
}

// rolloutOf is channel's rollout, or a new one with the default halt rule.
func rolloutOf(rollouts []Rollout, program, channel string) Rollout {
	if i := slices.IndexFunc(rollouts, func(r Rollout) bool { return r.Channel == channel }); i >= 0 {
		return rollouts[i]
	}
	return Rollout{Program: program, Channel: channel, HaltThreshold: DefaultHaltThreshold, HaltMinAttempts: DefaultHaltMinAttempts}
}

// newerListing reports an ingested offer listing channel issued after issuedAt.
func newerListing(rels []Release, channel string, issuedAt int64) bool {
	for _, r := range rels {
		if r.Status != ReleaseIngested {
			continue
		}
		for _, so := range r.Offers {
			if so.IssuedAt > issuedAt && slices.Contains(so.Channels, channel) {
				return true
			}
		}
	}
	return false
}
