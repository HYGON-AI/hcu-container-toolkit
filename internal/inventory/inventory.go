/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

// Package inventory provides the common advisory admission view for both CLIs.
// Actual admission always rechecks under the host transaction lock.
package inventory

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"hcu-container-toolkit/internal/admission"
	"hcu-container-toolkit/internal/config"
	"hcu-container-toolkit/internal/devices"
	hcuTracker "hcu-container-toolkit/internal/hcu-tracker"
	"hcu-container-toolkit/internal/vhcu"
)

type Virtual struct {
	Index   int
	Source  string
	Tenants []Tenant
}
type Tenant struct {
	admission.Lease
	Status string
	Reason string
}
type Card struct {
	BusID       string
	DriverIndex int
	Present     bool
	Policy      hcuTracker.PhysicalStatus
	Whole       []admission.Lease
	Virtual     []Virtual
	States      []*vhcu.State
	Denied      []string
}
type Snapshot struct {
	PolicyEnabled bool
	Cards         []Card
	Issues        []error
	Unsupported   bool
}

// Inspect gathers all sources under admission, without allocating resources or
// changing policy/state. A failed source remains visible as unknown and denies
// an optimistic whole-card verdict. Missing hardware retains saved owners.
func Inspect(cfg *config.Config) (Snapshot, error) {
	var result Snapshot
	err := admission.Default().WithLock(func(tx *admission.Transaction) error {
		policy, policyErr := hcuTracker.ReadSnapshot()
		leases, leaseErr := tx.Leases()
		states, stateErr := vhcu.NewStateStore(cfg.HCUContainerRuntimeConfig.VHCU.StateDir, "", time.Second).List()
		backend, physical, backendErr := vhcu.InspectionBackend(cfg.HCUContainerRuntimeConfig.VHCU.HysmiPath)
		rows := map[string][]vhcu.VDeviceInfo{}
		identities := map[int]string{}
		var issues []error
		for _, err := range []error{policyErr, leaseErr, stateErr, backendErr} {
			if err != nil {
				issues = append(issues, err)
			}
		}
		unsupported := backend == nil && backendErr == nil
		if backend != nil {
			for _, card := range physical {
				virtual, err := backend.ListVDevices(card.Index)
				if err != nil {
					issues = append(issues, fmt.Errorf("virtual inventory for %s: %w", card.BusID, err))
					continue
				}
				for _, v := range virtual {
					if v.DeviceIndex != card.Index {
						issues = append(issues, fmt.Errorf("vHCU %d has inconsistent parent", v.Index))
					}
					_, identity, _ := devices.ReadVirtualConfig(filepath.Join("/etc/vdev", fmt.Sprintf("vdev%d.conf", v.Index)))
					identities[v.Index] = identity
				}
				rows[card.BusID] = virtual
			}
		} else if unsupported {
			catalog, err := devices.Catalog()
			if err != nil {
				issues = append(issues, err)
			}
			for _, card := range catalog {
				physical = append(physical, vhcu.PhysicalDevice{Index: -1, BusID: card.BusID})
			}
		}
		result = build(policy, leases, states, physical, rows, identities, issues)
		result.Unsupported = unsupported
		return nil
	})
	return result, err
}

func build(policy hcuTracker.Snapshot, leases []admission.Lease, states []*vhcu.State, physical []vhcu.PhysicalDevice, rows map[string][]vhcu.VDeviceInfo, identities map[int]string, issues []error) Snapshot {
	result := Snapshot{PolicyEnabled: policy.Enabled, Issues: slices.Clone(issues)}
	cards := map[string]*Card{}
	cardFor := func(bus string) *Card {
		if bus == "" {
			bus = "unknown"
		}
		if cards[bus] == nil {
			cards[bus] = &Card{BusID: bus, DriverIndex: -1, Policy: policy.Cards[bus]}
		}
		return cards[bus]
	}
	for _, p := range physical {
		c := cardFor(p.BusID)
		c.DriverIndex = p.Index
		c.Present = true
	}
	for bus := range policy.Cards {
		cardFor(bus)
	}
	for _, st := range states {
		bus := st.PciBusID
		if bus == "" {
			result.Issues = append(result.Issues, fmt.Errorf("unknown parent for allocation %s", st.ContainerID))
		}
		c := cardFor(bus)
		c.States = append(c.States, st)
	}
	for _, l := range leases {
		for _, bus := range l.BusIDs {
			c := cardFor(bus)
			c.Whole = append(c.Whole, l)
		}
		for _, v := range l.VirtualDevices {
			cardFor(v.BusID)
		}
	}
	for bus, c := range cards {
		virtual := map[int]*Virtual{}
		for _, row := range rows[bus] {
			source := "external"
			for _, st := range c.States {
				if st.VdevIndex == row.Index {
					source = "unverified-dynamic-record"
					if st.Identity != "" && st.Identity == identities[row.Index] {
						source = "dynamic-record"
					}
				}
			}
			virtual[row.Index] = &Virtual{Index: row.Index, Source: source}
		}
		hasAccess := false
		for _, l := range leases {
			for _, v := range l.VirtualDevices {
				if v.BusID == bus {
					hasAccess = true
					if virtual[v.Index] == nil {
						virtual[v.Index] = &Virtual{Index: v.Index, Source: "absent-or-unknown"}
					}
					present := slices.ContainsFunc(rows[bus], func(row vhcu.VDeviceInfo) bool { return row.Index == v.Index })
					status, reason := virtualAccessStatus(l, v, states, identities[v.Index], present)
					virtual[v.Index].Tenants = append(virtual[v.Index].Tenants, Tenant{Lease: l, Status: status, Reason: reason})
				}
			}
		}
		for _, v := range virtual {
			c.Virtual = append(c.Virtual, *v)
		}
		slices.SortFunc(c.Virtual, func(a, b Virtual) int { return a.Index - b.Index })
		if !c.Present {
			c.Denied = append(c.Denied, "physical device absent or unknown")
		}
		if len(rows[bus]) > 0 {
			c.Denied = append(c.Denied, "driver vHCU instances exist")
		}
		if hasAccess {
			c.Denied = append(c.Denied, "virtual access leases exist")
		}
		if len(c.States) > 0 {
			c.Denied = append(c.Denied, "dynamic ownership records require reconciliation")
		}
		if policy.Enabled && c.Policy.Exclusive && (len(c.Whole) > 0 || len(c.Policy.Reservations) > 0 || len(c.Policy.LegacyOwners) > 0) {
			c.Denied = append(c.Denied, "exclusive whole-card reservation exists")
		}
		if len(result.Issues) > 0 {
			c.Denied = append(c.Denied, "inventory unknown")
		}
		result.Cards = append(result.Cards, *c)
	}
	slices.SortFunc(result.Cards, func(a, b Card) int { return strings.Compare(a.BusID, b.BusID) })
	return result
}

// These are advisory diagnostics for existing leases, never authorization or
// revocation. Missing evidence must not be reported as a valid dynamic owner.
func virtualAccessStatus(lease admission.Lease, v admission.VirtualDevice, states []*vhcu.State, identity string, present bool) (string, string) {
	var owner *vhcu.State
	for _, st := range states {
		if st.VdevIndex != v.Index && !slices.Contains(st.Candidates, v.Index) {
			if st.VdevIndex == vhcu.Unset && (st.PciBusID == "" || st.PciBusID == v.BusID) {
				return "unverified", "unresolved dynamic allocation requires reconciliation"
			}
			continue
		}
		if owner != nil {
			return "unverified", "conflicting dynamic ownership records"
		}
		owner = st
	}
	if !present || identity == "" || v.Identity == "" || identity != v.Identity {
		return "unverified", "driver instance or access configuration identity is absent or changed"
	}
	if owner == nil {
		return "shared", "external static instance"
	}
	if owner.VdevIndex != v.Index || owner.PciBusID != v.BusID || owner.Identity == "" || owner.Identity != identity {
		return "unverified", "dynamic ownership identity is unknown or changed"
	}
	if owner.Phase != vhcu.PhaseActive {
		return "blocked", "dynamic allocation is " + owner.Phase
	}
	if len(owner.RuntimeCommand) == 0 || len(lease.RuntimeCommand) == 0 {
		return "unverified", "OCI runtime scope is unknown"
	}
	if owner.ContainerID != lease.ContainerID || !slices.Equal(owner.RuntimeCommand, lease.RuntimeCommand) {
		return "unauthorized-tenant", "access tenant differs from the scoped dynamic owner"
	}
	return "authorized", "active dynamic owner"
}

func (s Snapshot) Print(w io.Writer) error {
	fmt.Fprintf(w, "Admission inventory (advisory snapshot); whole-card policy enabled=%t\n", s.PolicyEnabled)
	if s.Unsupported {
		fmt.Fprintln(w, "Driver explicitly does not support virtual devices")
	}
	for _, err := range s.Issues {
		fmt.Fprintf(w, "  UNKNOWN: %v\n", err)
	}
	for _, c := range s.Cards {
		policy := "shared"
		if c.Policy.Exclusive {
			policy = "exclusive"
		}
		verdict := "eligible subject to admission recheck"
		if len(c.Denied) > 0 {
			verdict = "denied: " + strings.Join(c.Denied, "; ")
		}
		fmt.Fprintf(w, "pci=%s driver=%d present=%t detached=%t policy=%s new-whole-card=%s\n", c.BusID, c.DriverIndex, c.Present, c.Policy.Detached, policy, verdict)
		slices.SortFunc(c.Whole, func(a, b admission.Lease) int { return strings.Compare(a.Token, b.Token) })
		seen := map[string]bool{}
		for _, l := range c.Whole {
			seen[l.Token] = true
			fmt.Fprintf(w, "  whole owner=%s scope=%q token=%s\n", l.ContainerID, l.RuntimeCommand, l.Token)
		}
		tokens := make([]string, 0, len(c.Policy.Reservations))
		for token := range c.Policy.Reservations {
			tokens = append(tokens, token)
		}
		slices.Sort(tokens)
		for _, token := range tokens {
			if !seen[token] {
				fmt.Fprintf(w, "  tracker-only owner=%s token=%s\n", c.Policy.Reservations[token], token)
			}
		}
		legacy := slices.Clone(c.Policy.LegacyOwners)
		slices.Sort(legacy)
		for _, id := range legacy {
			fmt.Fprintf(w, "  legacy whole owner=%s scope=unknown\n", id)
		}
		for _, st := range c.States {
			fmt.Fprintf(w, "  dynamic owner=%s vdev=%d phase=%s allocation=%s error=%q\n", st.ContainerID, st.VdevIndex, st.Phase, st.AllocationID, st.LastError)
		}
		for _, v := range c.Virtual {
			fmt.Fprintf(w, "  vdev=%d source=%s tenants=%d\n", v.Index, v.Source, len(v.Tenants))
			slices.SortFunc(v.Tenants, func(a, b Tenant) int { return strings.Compare(a.Token, b.Token) })
			for _, l := range v.Tenants {
				fmt.Fprintf(w, "    access owner=%s scope=%q token=%s status=%s reason=%q\n", l.ContainerID, l.RuntimeCommand, l.Token, l.Status, l.Reason)
			}
		}
	}
	return errors.Join(s.Issues...)
}
