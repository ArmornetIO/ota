package policy

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ArmornetIO/ota"
)

func TestResolveTakesEachSettingOnItsOwn(t *testing.T) {
	def := Settings{Track: Stable, Install: Auto}
	group := &Policy{Settings: Settings{Install: Manual}, Approved: "1.2.0"}
	client := &Policy{Settings: Settings{Track: Pin, Version: "1.1.0"}}

	e := Resolve(client, group, def)
	if e.Track != Pin || e.Version != "1.1.0" || e.TrackFrom != FromClient {
		t.Fatalf("track = %+v, want the client's pin", e)
	}
	if e.Install != Manual || e.InstallFrom != FromGroup || e.Approved != "1.2.0" {
		t.Fatalf("install = %+v, want the group's manual and approval", e)
	}
	if e := Resolve(nil, nil, Settings{}); e.Track != "" || e.Install != Auto || e.TrackFrom != FromDefault {
		t.Fatalf("no policy anywhere = %+v, want the claimed channel and auto", e)
	}
}

// offer is a parsed offer, as the server holds one after ingest.
func offer(t *testing.T, version string, security bool) ota.Offer {
	t.Helper()
	b, _ := json.Marshal(ota.Offer{Schema: ota.OfferSchema, Program: "app", Version: version, IssuedAt: 1, Security: security,
		Artifacts: []ota.Artifact{{OS: "linux", Arch: "amd64", SHA256: strings.Repeat("a", 64), Size: 1}}})
	o, err := ota.ParseOffer(b)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestAdmits(t *testing.T) {
	plain, fix := offer(t, "1.3.0", false), offer(t, "1.2.0", true)
	for _, c := range []struct {
		install    Install
		approved   string
		o          ota.Offer
		wantAdmits bool
	}{
		{Auto, "", plain, true},
		{Security, "", fix, true},
		{Security, "", plain, false},
		{Manual, "", fix, false},
		{Manual, "1.3.0", plain, true},
		{Manual, "1.2.0", plain, false},
	} {
		e := Resolve(&Policy{Settings: Settings{Install: c.install}, Approved: c.approved}, nil, Settings{})
		if got := e.Admits(c.o); got != c.wantAdmits {
			t.Errorf("%s approved=%q offer %s security=%v: admits %v, want %v", c.install, c.approved, c.o.Version, c.o.Security, got, c.wantAdmits)
		}
	}
}
