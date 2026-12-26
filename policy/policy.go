// Package policy is the update policy an ota server answers each check from:
// which version a client follows (its Track) and when that version goes on
// (its Install), set per client, per group and as a server default. It is
// the vocabulary and its rules only; the server stores policies and applies
// them.
package policy

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ArmornetIO/ota"
)

// ErrInvalid reports settings or a scope the policy does not know.
var ErrInvalid = errors.New("policy: invalid")

// Track is which version a client follows.
type Track string

const (
	// Stable follows the stable channel's rollout, halts included.
	Stable Track = "stable"
	// Beta follows the beta rollout, or stable's while it has nothing newer.
	Beta Track = "beta"
	// Pin holds a client at Settings.Version, older or newer than what it
	// runs; older only once a downgrade offer for it exists.
	Pin Track = "pin"
)

// tracks is the one table of tracks: whether each names its own version.
// Validate reads it; the empty track inherits.
var tracks = map[Track]struct{ versioned bool }{
	"":     {},
	Stable: {},
	Beta:   {},
	Pin:    {versioned: true},
}

// Install is when a version on a client's track goes on.
type Install string

const (
	Auto     Install = "auto"
	Security Install = "security"
	Manual   Install = "manual"
)

// installs is the one table of install modes: whether a release goes on
// without an approval. Validate and Effective.Admits read it.
var installs = map[Install]func(ota.Offer) bool{
	Auto:     func(ota.Offer) bool { return true },
	Security: func(o ota.Offer) bool { return o.Security },
	Manual:   func(ota.Offer) bool { return false },
}

// Level is where an effective setting came from: the client's own policy,
// its group's, or the server default.
type Level string

const (
	FromClient  Level = "client"
	FromGroup   Level = "group"
	FromDefault Level = "default"
)

// Scope prefixes. A policy is stored per client or per group; the server
// default is configuration and never stored.
const (
	groupPrefix  = "group:"
	clientPrefix = "client:"
)

// GroupScope and ClientScope name the two stored levels.
func GroupScope(id string) string  { return groupPrefix + id }
func ClientScope(id string) string { return clientPrefix + id }

// ValidScope reports a group or client scope with a non-empty id.
func ValidScope(scope string) bool {
	if len(scope) > 300 {
		return false
	}
	for _, p := range []string{groupPrefix, clientPrefix} {
		if id, ok := strings.CutPrefix(scope, p); ok && id != "" {
			return true
		}
	}
	return false
}

// Settings is what a policy chooses. An empty Track or Install inherits from
// the next level out; the two inherit independently.
type Settings struct {
	Track   Track   `json:"track,omitempty"`
	Version string  `json:"version,omitempty"`
	Install Install `json:"install,omitempty"`
}

// Validate refuses settings the tables do not know, a version on a track
// that names none, and a pin without one.
func (st Settings) Validate() error {
	t, ok := tracks[st.Track]
	switch {
	case !ok:
		return fmt.Errorf("%w: unknown track %q", ErrInvalid, st.Track)
	case !t.versioned && st.Version != "":
		return fmt.Errorf("%w: a version is set only with track %q", ErrInvalid, Pin)
	}
	if t.versioned {
		if _, err := ota.ParseVersion(st.Version); err != nil {
			return fmt.Errorf("%w: track %q needs a version", ErrInvalid, st.Track)
		}
	}
	if _, ok := installs[st.Install]; !ok && st.Install != "" {
		return fmt.Errorf("%w: unknown install mode %q", ErrInvalid, st.Install)
	}
	return nil
}

// ValidateDefault is Validate for a server default, which may not pin: no
// signed offer was checked for it.
func (st Settings) ValidateDefault() error {
	if st.Track == Pin {
		return fmt.Errorf("%w: a default cannot pin a version", ErrInvalid)
	}
	return st.Validate()
}

// Policy is one scope's settings, and the version an admin approved for it.
type Policy struct {
	Program string `json:"program"`
	Scope   string `json:"scope"`
	Settings
	// Approved lets a waiting release of exactly this version through under
	// the security and manual install modes.
	Approved  string    `json:"approved,omitempty"`
	UpdatedBy string    `json:"updated_by,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Change is one entry of the append-only history: a settings change, a
// clear, or an approval.
type Change struct {
	ID       string    `json:"id"`
	Program  string    `json:"program"`
	Scope    string    `json:"scope"`
	From     Settings  `json:"from"`
	To       Settings  `json:"to"`
	Cleared  bool      `json:"cleared,omitempty"`
	Approved string    `json:"approved,omitempty"`
	By       string    `json:"by,omitempty"`
	At       time.Time `json:"at"`
}
