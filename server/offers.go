package server

import (
	"context"
	"fmt"
	"slices"

	"github.com/ArmornetIO/ota"
)

// anyChannel matches offers whatever channels they list; it is not a valid
// channel name, so no client can claim it.
const anyChannel = "*"

// offerSet is one program's ingested offers, read once per decision, judged at
// now (Unix ms; 0 ignores expiry).
type offerSet struct {
	rels []Release
	now  int64
}

func (s *Server) offers(ctx context.Context, program string, now int64) (offerSet, error) {
	rels, err := s.opts.Store.Releases(ctx, program)
	return offerSet{rels: rels, now: now}, err
}

// find returns the newest offer for version that admits channel, was issued
// after after, has not expired and satisfies want (nil accepts all).
func (set offerSet) find(version, channel string, after int64, want func(StoredOffer) bool) *StoredOffer {
	var best *StoredOffer
	for _, r := range set.rels {
		if r.Status != ReleaseIngested || r.Version != version {
			continue
		}
		for i := range r.Offers {
			o := r.Offers[i]
			if set.usable(o, channel, after) && (want == nil || want(o)) && (best == nil || o.IssuedAt > best.IssuedAt) {
				best = &o
			}
		}
	}
	return best
}

func (set offerSet) usable(o StoredOffer, channel string, after int64) bool {
	switch {
	case o.IssuedAt <= after:
		return false
	case channel != anyChannel && len(o.Channels) > 0 && !slices.Contains(o.Channels, channel):
		return false
	}
	return set.now == 0 || o.ExpiresAt == 0 || o.ExpiresAt > set.now
}

// isDowngrade reads the publisher's downgrade mark. The bytes verified at
// ingest, so parsing them again here reads a trusted record.
func isDowngrade(o StoredOffer) bool {
	of, err := ota.ParseOffer(o.Signed.Offer)
	return err == nil && of.Downgrade
}

// CheckSignedVersion reports ErrNoRelease unless some ingested offer, for any
// channel, signs version. Expiry does not count: a re-signed offer may not
// have landed yet, and nothing is served until it has.
func (s *Server) CheckSignedVersion(ctx context.Context, program, version string) error {
	return s.requireSignedVersion(ctx, program, version, anyChannel)
}

// requireSignedVersion: pins, rollouts and policies can only name a version
// the publisher signed an offer for, here one admitting channel.
func (s *Server) requireSignedVersion(ctx context.Context, program, version, channel string) error {
	set, err := s.offers(ctx, program, 0)
	if err != nil {
		return err
	}
	if set.find(version, channel, 0, nil) == nil {
		return fmt.Errorf("%w: %s %s", ErrNoRelease, program, version)
	}
	return nil
}

// HasDowngradeOffer reports whether an offer marked downgrade signs version,
// which a client running something newer needs before it will step back.
func (s *Server) HasDowngradeOffer(ctx context.Context, program, version string) (bool, error) {
	set, err := s.offers(ctx, program, s.now().UnixMilli())
	if err != nil {
		return false, err
	}
	return set.find(version, anyChannel, 0, isDowngrade) != nil, nil
}
