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

func TestInventoryIdentifiesUnauthorizedDynamicTenants(t *testing.T) {
	scope := []string{"/runc", "--root", "/scope", "list", "--format", "json"}
	for _, tc := range []struct {
		name, id, phase, stateIdentity, leaseIdentity, want string
		scope                                               []string
	}{
		{name: "owner", id: "owner", phase: vhcu.PhaseActive, stateIdentity: "config", leaseIdentity: "config", scope: scope, want: "authorized"},
		{name: "foreign owner", id: "borrower", phase: vhcu.PhaseActive, stateIdentity: "config", leaseIdentity: "config", scope: scope, want: "unauthorized-tenant"},
		{name: "same ID foreign scope", id: "owner", phase: vhcu.PhaseActive, stateIdentity: "config", leaseIdentity: "config", scope: []string{"/other-runc"}, want: "unauthorized-tenant"},
		{name: "unknown scope", id: "owner", phase: vhcu.PhaseActive, stateIdentity: "config", leaseIdentity: "config", want: "unverified"},
		{name: "recycled config", id: "borrower", phase: vhcu.PhaseActive, stateIdentity: "old", leaseIdentity: "config", scope: scope, want: "unverified"},
		{name: "stale access", id: "owner", phase: vhcu.PhaseActive, stateIdentity: "config", leaseIdentity: "old", scope: scope, want: "unverified"},
		{name: "pending", id: "owner", phase: vhcu.PhasePending, stateIdentity: "config", leaseIdentity: "config", scope: scope, want: "blocked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lease := admission.Lease{ContainerID: tc.id, RuntimeCommand: tc.scope, Token: "token", VirtualDevices: []admission.VirtualDevice{{Index: 7, BusID: "bus", Identity: tc.leaseIdentity}}}
			states := []*vhcu.State{{ContainerID: "owner", RuntimeCommand: scope, VdevIndex: 7, PciBusID: "bus", Phase: tc.phase, Identity: tc.stateIdentity}}
			s := build(hcuTracker.Snapshot{}, []admission.Lease{lease}, states, []vhcu.PhysicalDevice{{BusID: "bus"}}, map[string][]vhcu.VDeviceInfo{"bus": {{Index: 7}}}, map[int]string{7: "config"}, nil)
			var out bytes.Buffer
			if err := s.Print(&out); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), "status="+tc.want) || !strings.Contains(out.String(), "access owner="+tc.id) {
				t.Fatalf("tenant verdict missing: %s", out.String())
			}
		})
	}
}

func TestUnknownLegacyParentDeniesEveryCard(t *testing.T) {
	states := []*vhcu.State{{ContainerID: "pending", VdevIndex: vhcu.Unset, DeviceIndex: 9, Phase: vhcu.PhasePending}}
	s := build(hcuTracker.Snapshot{}, nil, states, []vhcu.PhysicalDevice{{Index: 3, BusID: "a"}, {Index: 9, BusID: "b"}}, nil, nil, nil)
	if len(s.Issues) == 0 {
		t.Fatal("legacy driver index was treated as stable physical identity")
	}
	for _, card := range s.Cards {
		if len(card.Denied) == 0 {
			t.Fatalf("unknown parent left card %s eligible", card.BusID)
		}
	}
}

func TestTenantDiagnosticsPreserveUncertaintyAndStaticSharing(t *testing.T) {
	scope := []string{"/runc"}
	for _, tc := range []struct {
		name   string
		states []*vhcu.State
		want   string
	}{
		{name: "external static", want: "shared"},
		{name: "ambiguous creation", states: []*vhcu.State{{ContainerID: "creating", Phase: vhcu.PhasePending, VdevIndex: vhcu.Unset, PciBusID: "bus"}}, want: "unverified"},
		{name: "conflicting owners", states: []*vhcu.State{
			{ContainerID: "a", Phase: vhcu.PhaseActive, VdevIndex: 7, PciBusID: "bus", Identity: "config", RuntimeCommand: scope},
			{ContainerID: "b", Phase: vhcu.PhaseActive, VdevIndex: 7, PciBusID: "bus", Identity: "config", RuntimeCommand: scope},
		}, want: "unverified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			leases := []admission.Lease{{ContainerID: "tenant", Token: "token", RuntimeCommand: scope, VirtualDevices: []admission.VirtualDevice{{Index: 7, BusID: "bus", Identity: "config"}}}}
			s := build(hcuTracker.Snapshot{}, leases, tc.states, []vhcu.PhysicalDevice{{BusID: "bus"}}, map[string][]vhcu.VDeviceInfo{"bus": {{Index: 7}}}, map[int]string{7: "config"}, nil)
			var out bytes.Buffer
			if err := s.Print(&out); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), "status="+tc.want) {
				t.Fatalf("wrong diagnostic: %s", out.String())
			}
		})
	}
}

func TestTenantOnReusedIndexNeedsMatchingDriverParent(t *testing.T) {
	scope := []string{"/runc"}
	states := []*vhcu.State{{ContainerID: "owner", RuntimeCommand: scope, VdevIndex: 7, PciBusID: "old", Phase: vhcu.PhaseActive, Identity: "config"}}
	leases := []admission.Lease{{ContainerID: "owner", RuntimeCommand: scope, Token: "token", VirtualDevices: []admission.VirtualDevice{{Index: 7, BusID: "old", Identity: "config"}}}}
	s := build(hcuTracker.Snapshot{}, leases, states, []vhcu.PhysicalDevice{{BusID: "old"}, {BusID: "new"}}, map[string][]vhcu.VDeviceInfo{"new": {{Index: 7}}}, map[int]string{7: "config"}, nil)
	var out bytes.Buffer
	if err := s.Print(&out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "status=unverified") || strings.Contains(out.String(), "status=authorized") {
		t.Fatalf("reused global index granted a false verdict: %s", out.String())
	}
}
