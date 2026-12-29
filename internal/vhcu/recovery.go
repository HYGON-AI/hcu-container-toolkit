/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package vhcu

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"hcu-container-toolkit/internal/admission"
)

// ResolveOptions selects one recovery action. Confirm is the token returned by
// a prior preview; it binds confirmation to the exact record and action.
type ResolveOptions struct {
	VdevIndex *int
	Forget    bool
	Confirm   string
}

// Resolution describes a preview or a committed ownership-record change.
// Recovery never creates, stops, destroys or edits driver resources/configs.
type Resolution struct {
	ContainerID  string `json:"containerID"`
	AllocationID string `json:"allocationID"`
	Action       string `json:"action"`
	VdevIndex    int    `json:"vdevIndex"`
	PciBusID     string `json:"pciBusID"`
	Confirmation string `json:"confirmation"`
	Applied      bool   `json:"applied"`
}

// Resolve provides a checked recovery path for allocations that GC preserves.
// A verified instance is moved to releasing for a subsequent GC. Forget only
// removes a record after absence has been proved, without touching config files.
func (m *Manager) Resolve(id string, opts ResolveOptions, probe ContainerProbe) (*Resolution, error) {
	return m.resolve(id, opts, probe, func(st *State) (bool, error) {
		if st.CreatorPID <= 0 || st.CreatorStartTime == "" || st.BootID == "" {
			return false, fmt.Errorf("record has no reliable creator identity")
		}
		return creatorRunning(st)
	})
}

func (m *Manager) resolve(id string, opts ResolveOptions, probe ContainerProbe, creator func(*State) (bool, error)) (*Resolution, error) {
	if opts.Forget == (opts.VdevIndex != nil) || (opts.VdevIndex != nil && *opts.VdevIndex < 0) {
		return nil, fmt.Errorf("select exactly one of --forget or --vdev with a non-negative index")
	}
	if m.admissionStore == nil {
		return nil, fmt.Errorf("recovery requires an admission store")
	}
	var result *Resolution
	err := m.withLock(func(_ *admission.Transaction) error {
		st, err := m.states.Load(id)
		if err != nil {
			return err
		}
		if st == nil {
			return fmt.Errorf("no vHCU ownership record for container %s", id)
		}
		action, idx := "forget", st.VdevIndex
		if opts.VdevIndex != nil {
			action, idx = "resume-release", *opts.VdevIndex
		}
		encoded, err := json.Marshal(struct {
			State  *State
			Action string
			Index  int
		}{st, action, idx})
		if err != nil {
			return err
		}
		token := fmt.Sprintf("%x", sha256.Sum256(encoded))
		if opts.Confirm != "" && opts.Confirm != token {
			return fmt.Errorf("recovery confirmation is stale or belongs to another action; preview again")
		}
		if len(st.RuntimeCommand) == 0 || !filepath.IsAbs(st.RuntimeCommand[0]) || probe == nil {
			return fmt.Errorf("cannot establish the original OCI runtime scope for %s", id)
		}
		alive, err := creator(st)
		if err != nil {
			return fmt.Errorf("cannot confirm allocation creator exit; preserving record: %w", err)
		}
		if alive {
			return fmt.Errorf("allocation creator is still running; preserving record")
		}
		checkAbsent := func() error {
			status, err := probe(st)
			if err != nil {
				return fmt.Errorf("cannot confirm runtime owner absence: %w", err)
			}
			if status != ContainerAbsent {
				return fmt.Errorf("runtime container must be absent, not merely stopped (status=%d)", status)
			}
			return nil
		}
		if err := checkAbsent(); err != nil {
			return err
		}
		physical, rows, err := m.recoveryInventory()
		if err != nil {
			return err
		}
		if err := m.checkRecoveryAccess(st, idx); err != nil {
			return err
		}
		if opts.Forget {
			if err := checkForgetInventory(st, physical, rows); err != nil {
				return err
			}
		} else {
			if err := m.checkRecoveryInstance(st, idx, physical, rows); err != nil {
				return err
			}
		}
		// A final scoped runtime query is required even for a preview. Apply
		// repeats every check; a preview never serves as proof of live state.
		if err := checkAbsent(); err != nil {
			return err
		}
		result = &Resolution{ContainerID: id, AllocationID: st.AllocationID, Action: action, VdevIndex: idx, PciBusID: st.PciBusID, Confirmation: token}
		if opts.Confirm == "" {
			return nil
		}
		if opts.Forget {
			if err := m.states.Delete(id); err != nil {
				return err
			}
		} else {
			st.DeviceIndex = rows[idx].DeviceIndex
			st.VdevIndex, st.Phase = idx, PhaseReleasing
			st.Candidates, st.LastError = nil, ""
			if err := m.states.Save(st); err != nil {
				return err
			}
		}
		result.Applied = true
		m.logger.Infof("Resolved vHCU ownership for %s: action=%s allocation=%s vdev=%d", id, action, st.AllocationID, idx)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// All cards must be queryable: a global index may have moved to another card.
func (m *Manager) recoveryInventory() ([]PhysicalDevice, map[int]VDeviceInfo, error) {
	physical, err := m.backend.PhysicalDevices()
	if err != nil {
		return nil, nil, err
	}
	if len(physical) == 0 {
		return nil, nil, fmt.Errorf("no physical inventory; cannot prove virtual instance absence")
	}
	rows := map[int]VDeviceInfo{}
	buses, indices := map[string]bool{}, map[int]bool{}
	for _, p := range physical {
		bus := strings.ToLower(p.BusID)
		if p.Index < 0 || bus == "" || buses[bus] || indices[p.Index] {
			return nil, nil, fmt.Errorf("ambiguous physical identity in recovery inventory")
		}
		buses[bus], indices[p.Index] = true, true
		instances, err := m.backend.ListVDevices(p.Index)
		if err != nil {
			return nil, nil, err
		}
		for _, v := range instances {
			if _, duplicate := rows[v.Index]; v.Index < 0 || duplicate || v.DeviceIndex != p.Index {
				return nil, nil, fmt.Errorf("inconsistent recovery inventory for vHCU %d", v.Index)
			}
			rows[v.Index] = v
		}
	}
	return physical, rows, nil
}

func checkForgetInventory(st *State, physical []PhysicalDevice, rows map[int]VDeviceInfo) error {
	parent := Unset
	for _, p := range physical {
		if st.PciBusID != "" && strings.EqualFold(p.BusID, st.PciBusID) {
			parent = p.Index
		}
	}
	if st.PciBusID != "" && parent == Unset {
		return fmt.Errorf("recorded parent card is absent or unknown; cannot prove instance absence")
	}
	for idx, v := range rows {
		if idx == st.VdevIndex || slices.Contains(st.Candidates, idx) {
			return fmt.Errorf("vHCU %d still exists; cannot forget its possible ownership", idx)
		}
		// No committed index means the create may have produced any instance
		// on the parent. With no stable parent identity, require a drained host.
		if st.VdevIndex == Unset && (st.PciBusID == "" || v.DeviceIndex == parent) {
			return fmt.Errorf("unresolved allocation requires a drained parent card (or all cards when parent is unknown)")
		}
	}
	return nil
}

func (m *Manager) checkRecoveryAccess(st *State, idx int) error {
	leases, err := m.admissionStore.Leases()
	if err != nil {
		return err
	}
	for _, l := range leases {
		if len(l.BusIDs) > 0 && (st.PciBusID == "" || slices.Contains(l.BusIDs, st.PciBusID)) {
			return fmt.Errorf("whole-card access lease %s must be released before recovery", l.Token)
		}
		for _, v := range l.VirtualDevices {
			if v.Index == idx || v.Index == st.VdevIndex || slices.Contains(st.Candidates, v.Index) ||
				(st.VdevIndex == Unset && (st.PciBusID == "" || v.BusID == st.PciBusID)) {
				return fmt.Errorf("virtual access lease %s must be released before recovery", l.Token)
			}
		}
	}
	if m.allocator.legacyOccupied != nil {
		occupied, err := m.allocator.legacyOccupied()
		if err != nil {
			return err
		}
		for bus, used := range occupied {
			if used && (st.PciBusID == "" || strings.EqualFold(bus, st.PciBusID)) {
				return fmt.Errorf("tracker reservation on %s must be released before recovery", bus)
			}
		}
	}
	return nil
}

func (m *Manager) checkRecoveryInstance(st *State, idx int, physical []PhysicalDevice, rows map[int]VDeviceInfo) error {
	if st.PciBusID == "" || st.Identity == "" || st.BootID == "" ||
		(st.VdevIndex != idx && (st.VdevIndex != Unset || !slices.Contains(st.Candidates, idx) || slices.Contains(st.Before, idx))) {
		return fmt.Errorf("vHCU %d has no reliable original ownership identity; do not adopt by index", idx)
	}
	row, exists := rows[idx]
	if !exists {
		return fmt.Errorf("vHCU %d is absent", idx)
	}
	var parent *PhysicalDevice
	for i := range physical {
		if physical[i].Index == row.DeviceIndex && strings.EqualFold(physical[i].BusID, st.PciBusID) {
			parent = &physical[i]
		}
	}
	if parent == nil {
		return fmt.Errorf("vHCU %d is not on its recorded physical card", idx)
	}
	boot, err := m.bootID()
	if err != nil {
		return err
	}
	identity, err := m.confIdentity(idx)
	if err != nil {
		return err
	}
	if boot != st.BootID || identity != st.Identity {
		return fmt.Errorf("vHCU %d boot or configuration identity changed; refusing ownership recovery", idx)
	}
	if !row.ResourcesKnown || row.MemMiB != st.MemMiB ||
		(row.ComputeUnits != st.ComputeUnits && !(st.ComputeUnits == 0 && row.ComputeUnits == parent.ComputeUnits && parent.ComputeUnits > 0)) {
		return fmt.Errorf("vHCU %d resources are unknown or differ from the allocation", idx)
	}
	states, err := m.states.List()
	if err != nil {
		return err
	}
	for _, other := range states {
		if other.ContainerID == st.ContainerID {
			continue
		}
		if other.VdevIndex == idx || slices.Contains(other.Candidates, idx) ||
			(other.VdevIndex == Unset && (other.PciBusID == "" || strings.EqualFold(other.PciBusID, st.PciBusID))) {
			return fmt.Errorf("conflicting dynamic ownership record %s", other.ContainerID)
		}
	}
	return nil
}
