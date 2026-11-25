/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package hcuTracker

import "os"

// PhysicalStatus is a read-only policy/occupancy view keyed by stable PCI ID.
// Reservations are token -> owner; LegacyOwners have no token or OCI scope.
type PhysicalStatus struct {
	Exclusive    bool
	Detached     bool
	Reservations map[string]string
	LegacyOwners []string
}
type Snapshot struct {
	Initialized bool
	Enabled     bool
	Cards       map[string]PhysicalStatus
}

// ReadSnapshot never initializes, resets or persists tracker state.
func ReadSnapshot() (Snapshot, error) {
	if _, err := os.Stat(hcuTrackerFile); os.IsNotExist(err) {
		return Snapshot{Cards: map[string]PhysicalStatus{}}, nil
	} else if err != nil {
		return Snapshot{}, err
	}
	data, err := readHCUTrackerFile()
	if err != nil {
		return Snapshot{}, err
	}
	return policySnapshot(data), nil
}
func policySnapshot(data hcu_tracker_data_t) Snapshot {
	result := Snapshot{Initialized: true, Enabled: data.Enabled, Cards: map[string]PhysicalStatus{}}
	merged := map[string]hcu_status_t{}
	for bus, status := range data.Detached {
		merged[bus] = normalizedStatus(status)
	}
	for idx, status := range data.HCUsStatus {
		bus := data.Buses[idx]
		merged[bus] = mergeReservations(merged[bus], status)
	}
	for bus, status := range merged {
		_, detached := data.Detached[bus]
		result.Cards[bus] = PhysicalStatus{Exclusive: data.Policies[bus] == EXCLUSIVE_ACCESS, Detached: detached, Reservations: status.Reservations, LegacyOwners: legacyOwners(status)}
	}
	return result
}
