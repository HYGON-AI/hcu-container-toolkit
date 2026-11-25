/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package hcuTracker

import (
	"hcu-container-toolkit/internal/hyhcu"
	"strings"
	"testing"
)

func TestTopologyReorderPreservesPhysicalPolicyAndReservation(t *testing.T) {
	data := hcu_tracker_data_t{Buses: map[int]string{0: "a", 1: "b"}, HCUsStatus: map[int]hcu_status_t{0: {Accessibility: EXCLUSIVE_ACCESS, ContainerIds: []string{"owner"}, Reservations: map[string]string{"token": "owner"}}, 1: {Accessibility: SHARED_ACCESS}}}
	next, err := reconcileTopology(data, map[int]hyhcu.DeviceInfo{0: {}, 1: {}, 2: {}}, map[int]string{0: "b", 1: "a", 2: "a"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{1, 2} {
		status := next.HCUsStatus[id]
		if status.Accessibility != EXCLUSIVE_ACCESS || status.Reservations["token"] != "owner" {
			t.Fatal("policy or owner moved with index")
		}
	}
	if reservationCount(next.HCUsStatus[0]) != 0 {
		t.Fatal("old index retained occupancy")
	}
	next, err = reconcileTopology(next, map[int]hyhcu.DeviceInfo{0: {}}, map[int]string{0: "b"}, nil)
	if err != nil || next.Detached["a"].Reservations["token"] != "owner" {
		t.Fatalf("lost detached owner: %v", err)
	}
	released := releaseStatus(next.Detached["a"], "owner", "token")
	if reservationCount(released) != 0 {
		t.Fatal("detached owner cannot release")
	}
	next, err = reconcileTopology(next, map[int]hyhcu.DeviceInfo{4: {}}, map[int]string{4: "a"}, nil)
	if err != nil || len(next.Detached) != 0 || next.HCUsStatus[4].Reservations["token"] != "owner" {
		t.Fatalf("returning card lost state: %v", err)
	}
}
func TestUnknownLegacyTopologyIsNotGuessed(t *testing.T) {
	_, err := reconcileTopology(hcu_tracker_data_t{HCUsStatus: map[int]hcu_status_t{0: {ContainerIds: []string{"owner"}}}}, nil, nil, nil)
	if err == nil {
		t.Fatal("legacy topology change guessed identity")
	}
}
func TestReleaseUsesRecordedIdentityWithoutQueryingHardware(t *testing.T) {
	tracker, data := testTracker(t, true, map[int]hcu_status_t{0: {ContainerIds: []string{"owner"}, Reservations: map[string]string{"token": "owner"}}})
	tracker.readHCUTrackerSnapshot = tracker.readHCUTrackerFile
	tracker.readHCUTrackerFile = func() (hcu_tracker_data_t, error) {
		t.Fatal("release queried current topology")
		return hcu_tracker_data_t{}, nil
	}
	if err := tracker.ReleaseReservation("owner", "token"); err != nil {
		t.Fatal(err)
	}
	if reservationCount(data.HCUsStatus[0]) != 0 {
		t.Fatal("owner not released")
	}
}

func TestConflictingTokenOwnersRejectedBeforeMigration(t *testing.T) {
	for _, data := range []string{
		`{"hcusStatus":{"0":{"containerIds":["a","b"],"containerLeases":{"a":"token"},"reservations":{"token":"b"}}},"hcusInfo":{"0":{}}}`,
		`{"hcusStatus":{"0":{"containerIds":["a"],"reservations":{"token":"a"}},"1":{"containerIds":["b"],"reservations":{"token":"b"}}},"hcusInfo":{"0":{},"1":{}}}`,
	} {
		if _, err := decodeTrackerData(strings.NewReader(data)); err == nil {
			t.Fatal("conflicting token owners accepted")
		}
	}
}
