/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package hcuTracker

import (
	"hcu-container-toolkit/internal/hyhcu"
	"slices"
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

func TestBDFSelectionUsesPhysicalIdentity(t *testing.T) {
	const bus = "0000:AF:00.0"
	tracker, data := testTracker(t, true, map[int]hcu_status_t{
		0: {Accessibility: SHARED_ACCESS},
		1: {Accessibility: SHARED_ACCESS},
		2: {Accessibility: SHARED_ACCESS},
	})
	data.Buses = map[int]string{0: "0000:81:00.0", 1: bus, 2: bus}
	if err := tracker.MakeHCUsExclusive(" 0000:af:00.0,0000:AF:00.0 "); err != nil {
		t.Fatal(err)
	}
	if data.HCUsStatus[0].Accessibility != SHARED_ACCESS {
		t.Fatal("BDF selection changed an unrelated physical card")
	}
	for _, id := range []int{1, 2} {
		if data.HCUsStatus[id].Accessibility != EXCLUSIVE_ACCESS {
			t.Fatalf("XCP partition %d did not receive the physical card policy", id)
		}
	}
	ids, err := tracker.ReserveHCUsWithToken("0000:af:00.0", "owner", "token")
	if err != nil || !slices.Equal(ids, []int{1, 2}) {
		t.Fatalf("unexpected BDF reservation: %v %v", ids, err)
	}
	if reservationCount(data.HCUsStatus[0]) != 0 {
		t.Fatal("BDF reservation occupied another card")
	}
	if err := tracker.MakeHCUsShared("0000:af:00.0"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{1, 2} {
		if data.HCUsStatus[id].Accessibility != SHARED_ACCESS || data.HCUsStatus[id].Reservations["token"] != "owner" {
			t.Fatal("sharing the selected physical card lost its reservation")
		}
	}
}

func TestMixedBDFSelectionAndInvalidTargets(t *testing.T) {
	const bus = "0000:af:00.0"
	for _, tc := range []struct {
		name, selection string
		wantErr         bool
	}{
		{name: "mixed index", selection: "0," + bus},
		{name: "mixed UUID", selection: "0xabcdef0123456789," + bus},
		{name: "unknown BDF", selection: "0,0000:ff:00.0", wantErr: true},
		{name: "malformed BDF", selection: "0,af:invalid", wantErr: true},
		{name: "detached BDF", selection: "0,0000:82:00.0", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tracker, data := testTracker(t, true, map[int]hcu_status_t{
				0: {Accessibility: SHARED_ACCESS},
				1: {Accessibility: SHARED_ACCESS},
				2: {Accessibility: SHARED_ACCESS},
			})
			data.Buses = map[int]string{0: "0000:81:00.0", 1: bus, 2: bus, 3: "0000:82:00.0"}
			data.Detached = map[string]hcu_status_t{"0000:82:00.0": {ContainerIds: []string{"old"}}}
			status := data.HCUsStatus[0]
			status.UUID = "0xabcdef0123456789"
			data.HCUsStatus[0] = status
			err := tracker.MakeHCUsExclusive(tc.selection)
			if (err != nil) != tc.wantErr {
				t.Fatalf("unexpected policy verdict: %v", err)
			}
			for _, status := range data.HCUsStatus {
				want := EXCLUSIVE_ACCESS
				if tc.wantErr {
					want = SHARED_ACCESS
				}
				if status.Accessibility != want {
					t.Fatal("policy changed a subset of the selected cards")
				}
			}
			_, err = tracker.ReserveHCUsWithToken(tc.selection, "new", "token")
			if (err != nil) != tc.wantErr {
				t.Fatalf("unexpected reservation verdict: %v", err)
			}
			for _, status := range data.HCUsStatus {
				want := 1
				if tc.wantErr {
					want = 0
				}
				if reservationCount(status) != want {
					t.Fatal("reservation changed a subset of the selected cards")
				}
			}
		})
	}
}

func TestTrackerSelectorsUseSnapshot(t *testing.T) {
	tracker, data := testTracker(t, true, map[int]hcu_status_t{
		2: {UUID: "0xABCDEF0123456789"},
		5: {UUID: "0x1234567890ABCDEF"},
		6: {UUID: "0x1234567890ABCDEF"},
	})
	data.Buses = map[int]string{2: "0000:81:00.0", 5: "0000:82:00.0", 6: "0000:82:00.0"}
	for _, tc := range []struct {
		selection string
		ids       []int
		invalid   bool
	}{
		{selection: "all", ids: []int{2, 5, 6}},
		{selection: "2,5-6", ids: []int{2, 5, 6}},
		{selection: "abcdef0123456789,0000:82:00.0", ids: []int{2, 5, 6}},
		{selection: "0X1234567890ABCDEF", ids: []int{5, 6}},
		{selection: "0,2", invalid: true},
		{selection: "2-5", invalid: true},
		{selection: "0x9999999999999999", invalid: true},
		{selection: "2,", invalid: true},
		{selection: "-1", invalid: true},
		{selection: "6-5", invalid: true},
		{selection: "0-9223372036854775807", invalid: true},
	} {
		t.Run(tc.selection, func(t *testing.T) {
			ids, bad, ranges, err := tracker.resolveHCUsList(tc.selection, *data)
			if err != nil {
				t.Fatal(err)
			}
			if (len(bad)+len(ranges) > 0) != tc.invalid {
				t.Fatalf("invalid verdict: ids=%v bad=%v ranges=%v", ids, bad, ranges)
			}
			if !tc.invalid && !slices.Equal(ids, tc.ids) {
				t.Fatalf("selection did not use snapshot: got %v want %v", ids, tc.ids)
			}
		})
	}
}

func TestTrackerRejectsAmbiguousUUIDWithoutPolicyChanges(t *testing.T) {
	tracker, data := testTracker(t, true, map[int]hcu_status_t{
		0: {UUID: "0xabcdef0123456789", Accessibility: SHARED_ACCESS},
		1: {UUID: "0xabcdef0123456789", Accessibility: SHARED_ACCESS},
	})
	data.Buses = map[int]string{0: "0000:81:00.0", 1: "0000:82:00.0"}
	if err := tracker.MakeHCUsExclusive("0xabcdef0123456789"); err == nil {
		t.Fatal("ambiguous UUID accepted")
	}
	for _, status := range data.HCUsStatus {
		if status.Accessibility != SHARED_ACCESS {
			t.Fatal("ambiguous UUID changed policy")
		}
	}
}
