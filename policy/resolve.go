package policy

import (
	"slices"

	"github.com/ArmornetIO/ota"
)

// Effective is a client's resolved policy, each setting with its level.
type Effective struct {
	Track       Track   `json:"track"`
	Version     string  `json:"version,omitempty"`
	Install     Install `json:"install"`
	Approved    string  `json:"approved,omitempty"`
	TrackFrom   Level   `json:"track_from"`
	InstallFrom Level   `json:"install_from"`

	// approvals are the client's and its group's; either lets a release
	// through, so a group-wide approval is not shadowed by a client's older one.
	approvals []string
}

// layer is one stored policy and the level it reports as.
type layer struct {
	p    *Policy
	from Level
}

// Resolve takes each setting from the most specific level that sets it:
// client, then group, then def. Either policy may be nil. An empty Track
// everywhere keeps the client on the channel it claims; an empty Install
// everywhere is Auto.
func Resolve(client, group *Policy, def Settings) Effective {
	e := Effective{Track: def.Track, Install: def.Install, TrackFrom: FromDefault, InstallFrom: FromDefault}
	for _, l := range []layer{{group, FromGroup}, {client, FromClient}} {
		e.apply(l)
	}
	if e.Install == "" {
		e.Install = Auto
	}
	return e
}

// apply lays one policy over what the levels outside it set.
func (e *Effective) apply(l layer) {
	if l.p == nil {
		return
	}
	if l.p.Track != "" {
		e.Track, e.Version, e.TrackFrom = l.p.Track, l.p.Version, l.from
	}
	if l.p.Install != "" {
		e.Install, e.InstallFrom = l.p.Install, l.from
	}
	if l.p.Approved != "" {
		e.Approved = l.p.Approved
		e.approvals = append(e.approvals, l.p.Approved)
	}
}

// Admits is the install gate for a candidate's offer: an approved version
// always goes on; otherwise the install mode decides.
func (e Effective) Admits(o ota.Offer) bool {
	if slices.Contains(e.approvals, o.SemVer().String()) {
		return true
	}
	allow, ok := installs[e.Install]
	return ok && allow(o)
}
