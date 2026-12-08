package tunnel

import (
	"path/filepath"
	"testing"
)

func TestHubEpochAndAddresses(t *testing.T) {
	dir := t.TempDir()
	ca, err := LoadOrCreateCA(filepath.Join(dir, "ca"))
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := LoadOrCreateCA(filepath.Join(dir, "other"))
	if err != nil {
		t.Fatal(err)
	}
	two, _ := ca.SignEpoch(2)
	forged, _ := foreign.SignEpoch(9)
	if VerifyEpoch(ca.Cert, two) != 2 || VerifyEpoch(ca.Cert, forged) != 0 || VerifyEpoch(ca.Cert, "9."+two[2:]) != 0 || VerifyEpoch(ca.Cert, "") != 0 {
		t.Fatal("epoch signatures")
	}

	a := &Agent{Dir: dir, hubs: hubList("hub.lan, https://standby.lan:6000/ ,hub.lan")}
	a.Hub = a.hubs[0]
	if len(a.hubs) != 2 || a.Hub != "hub.lan:5081" {
		t.Fatalf("addresses: %v", a.hubs)
	}
	a.nextHub()
	if a.Hub != "standby.lan:6000" {
		t.Fatal("no rotation", a.Hub)
	}
	a.nextHub()
	if a.Hub != "hub.lan:5081" {
		t.Fatal("no wrap around", a.Hub)
	}

	if err := writePEM(a.path("ca.crt"), "CERTIFICATE", ca.Cert.Raw, 0o644); err != nil {
		t.Fatal(err)
	}
	// follows the newer hub, then refuses the old one
	if err := a.checkEpoch("", two); err != nil {
		t.Fatal(err)
	}
	one, _ := ca.SignEpoch(1)
	for _, offered := range []string{one, "", forged} {
		if err := a.checkEpoch(two, offered); err == nil {
			t.Fatalf("an old hub was accepted: %q", offered)
		}
	}
}
