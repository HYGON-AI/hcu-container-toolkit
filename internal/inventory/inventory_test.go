package inventory

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"hcu-container-toolkit/internal/admission"
	hcuTracker "hcu-container-toolkit/internal/hcu-tracker"
	"hcu-container-toolkit/internal/vhcu"
)

func TestWholeVerdictUsesEverySource(t *testing.T) {
	for _, tc := range []struct {
		name                                                               string
		enabled, exclusive, owner, virtual, access, state, unknown, denied bool
	}{
		{name: "free"},
		{name: "shared occupied", enabled: true, owner: true},
		{name: "disabled exclusive occupied", exclusive: true, owner: true},
		{name: "exclusive occupied", enabled: true, exclusive: true, owner: true, denied: true},
		{name: "external unmounted virtual", virtual: true, denied: true},
		{name: "access with absent instance", access: true, denied: true},
		{name: "pending allocation", state: true, denied: true},
		{name: "unknown", unknown: true, denied: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := hcuTracker.Snapshot{Enabled: tc.enabled, Cards: map[string]hcuTracker.PhysicalStatus{"bus": {Exclusive: tc.exclusive}}}
			var leases []admission.Lease
			if tc.owner {
				leases = append(leases, admission.Lease{BusIDs: []string{"bus"}, ContainerID: "whole", Token: "token"})
			}
			if tc.access {
				leases = append(leases, admission.Lease{VirtualDevices: []admission.VirtualDevice{{Index: 7, BusID: "bus"}}})
			}
			rows := map[string][]vhcu.VDeviceInfo{}
			if tc.virtual {
				rows["bus"] = []vhcu.VDeviceInfo{{Index: 7}}
			}
			var states []*vhcu.State
			if tc.state {
				states = append(states, &vhcu.State{ContainerID: "pending", PciBusID: "bus", Phase: vhcu.PhaseCreating})
			}
			var issues []error
			if tc.unknown {
				issues = append(issues, errors.New("driver failed"))
			}
			s := build(p, leases, states, []vhcu.PhysicalDevice{{BusID: "bus"}}, rows, nil, issues)
			if (len(s.Cards[0].Denied) > 0) != tc.denied {
				t.Fatalf("wrong verdict: %v", s.Cards[0].Denied)
			}
			var out bytes.Buffer
			err := s.Print(&out)
			if (err != nil) != tc.unknown {
				t.Fatalf("unknown error lost: %v", err)
			}
		})
	}
}

func TestInventoryRetainsDetachedAndShowsBorrowers(t *testing.T) {
	leases := []admission.Lease{{ContainerID: "borrower", Token: "t", VirtualDevices: []admission.VirtualDevice{{BusID: "gone", Index: 7}}}}
	s := build(hcuTracker.Snapshot{Cards: map[string]hcuTracker.PhysicalStatus{"gone": {Detached: true, Reservations: map[string]string{"old": "owner"}}}}, leases, nil, nil, nil, nil, nil)
	var out bytes.Buffer
	if err := s.Print(&out); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"present=false", "tracker-only owner=owner", "source=absent-or-unknown", "access owner=borrower", "new-whole-card=denied"} {
		if !strings.Contains(out.String(), text) {
			t.Fatalf("missing %s: %s", text, out.String())
		}
	}
}
