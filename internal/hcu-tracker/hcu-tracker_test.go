/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package hcuTracker

import (
	"hcu-container-toolkit/internal/hyhcu"
	"path/filepath"
	"strings"
	"testing"
)

func testTracker(t *testing.T, enabled bool, statuses map[int]hcu_status_t) (*hcu_tracker_t, *hcu_tracker_data_t) {
	t.Helper()
	data := &hcu_tracker_data_t{Enabled: enabled, HCUsStatus: statuses, HCUsInfo: map[int]hyhcu.DeviceInfo{}}
	tracker := &hcu_tracker_t{
		hcuTrackerLockFile:      filepath.Join(t.TempDir(), "tracker.lock"),
		isHCUTrackerInitialized: func() (bool, error) { return true, nil },
		readHCUTrackerFile:      func() (hcu_tracker_data_t, error) { return *data, nil },
		writeHCUTrackerFile:     func(v hcu_tracker_data_t) error { *data = v; return nil },
		validateHCUsInfo:        func(map[int]hyhcu.DeviceInfo) (bool, error) { return true, nil },
		parseHCUsList: func(string) ([]int, []string, []string, error) {
			if len(statuses) == 2 {
				return []int{0, 1}, nil, nil, nil
			}
			return []int{0}, nil, nil, nil
		},
	}
	return tracker, data
}
func TestMultiCardReservationIsAtomic(t *testing.T) {
	tracker, data := testTracker(t, true, map[int]hcu_status_t{0: {Accessibility: SHARED_ACCESS}, 1: {Accessibility: EXCLUSIVE_ACCESS, ContainerIds: []string{"old"}}})
	if _, err := tracker.ReserveHCUsWithToken("0,1", "new", "token"); err == nil {
		t.Fatal("conflicting request accepted")
	}
	if len(data.HCUsStatus[0].ContainerIds) != 0 {
		t.Fatal("failed request reserved a subset")
	}
}
func TestReservationReplayAndStaleRelease(t *testing.T) {
	for _, policy := range []accessibility{SHARED_ACCESS, EXCLUSIVE_ACCESS} {
		t.Run(map[accessibility]string{SHARED_ACCESS: "shared", EXCLUSIVE_ACCESS: "exclusive"}[policy], func(t *testing.T) {
			tracker, data := testTracker(t, true, map[int]hcu_status_t{0: {Accessibility: policy}})
			for range 2 {
				if _, err := tracker.ReserveHCUsWithToken("0", "owner", "first"); err != nil {
					t.Fatal(err)
				}
			}
			if len(data.HCUsStatus[0].ContainerIds) != 1 {
				t.Fatal("duplicate replay")
			}
			if err := tracker.ReleaseReservation("owner", "first"); err != nil {
				t.Fatal(err)
			}
			if _, err := tracker.ReserveHCUsWithToken("0", "owner", "second"); err != nil {
				t.Fatal(err)
			}
			if err := tracker.ReleaseReservation("owner", "first"); err != nil {
				t.Fatal(err)
			}
			if err := tracker.ReleaseHCUs("owner"); err != nil {
				t.Fatal(err)
			}
			if len(data.HCUsStatus[0].ContainerIds) != 1 {
				t.Fatal("stale or legacy hook released new reservation")
			}
		})
	}
}
func TestDisabledPolicyStillRecordsTokenizedReservations(t *testing.T) {
	tracker, data := testTracker(t, false, map[int]hcu_status_t{0: {Accessibility: EXCLUSIVE_ACCESS}})
	for _, id := range []string{"a", "b"} {
		if _, err := tracker.ReserveHCUsWithToken("0", id, id); err != nil {
			t.Fatal(err)
		}
	}
	if len(data.HCUsStatus[0].ContainerIds) != 2 {
		t.Fatal("disabled tracker lost basic occupancy")
	}
}
func TestLegacyDuplicateReleaseRemovesAllMatches(t *testing.T) {
	tracker, data := testTracker(t, true, map[int]hcu_status_t{0: {ContainerIds: []string{"a", "a", "b"}}})
	if err := tracker.ReleaseHCUs("a"); err != nil {
		t.Fatal(err)
	}
	if ids := data.HCUsStatus[0].ContainerIds; len(ids) != 1 || ids[0] != "b" {
		t.Fatal(ids)
	}
}

func TestPolicyChangesPreserveOccupancy(t *testing.T) {
	tracker, data := testTracker(t, false, map[int]hcu_status_t{0: {Accessibility: EXCLUSIVE_ACCESS, ContainerIds: []string{"a", "b"}, ContainerLeases: map[string]string{"a": "ta", "b": "tb"}}})
	if err := tracker.Enable(); err == nil {
		t.Fatal("enabled conflicting exclusive policy")
	}
	if data.Enabled {
		t.Fatal("failed enable changed state")
	}
	if err := tracker.MakeHCUsShared("0"); err != nil {
		t.Fatal(err)
	}
	if err := tracker.Enable(); err != nil {
		t.Fatal(err)
	}
	if len(data.HCUsStatus[0].ContainerIds) != 2 || normalizedStatus(data.HCUsStatus[0]).Reservations["ta"] != "a" {
		t.Fatal("policy change lost occupancy")
	}
}
func TestExclusivePolicyChangeIsAtomic(t *testing.T) {
	tracker, data := testTracker(t, true, map[int]hcu_status_t{0: {Accessibility: SHARED_ACCESS}, 1: {Accessibility: SHARED_ACCESS, ContainerIds: []string{"a", "b"}}})
	if err := tracker.MakeHCUsExclusive("0,1"); err == nil {
		t.Fatal("accepted conflicting policy")
	}
	if data.HCUsStatus[0].Accessibility != SHARED_ACCESS {
		t.Fatal("partially changed policy")
	}
}
func TestIncompleteTrackerStateFailsClosed(t *testing.T) {
	for _, raw := range []string{
		"null", "{}", `{"hcusStatus":{},"hcusInfo":null}`,
		`{"hcusStatus":{"0":{"containerIds":["owner"]}},"hcusInfo":{}}`,
		`{"hcusStatus":{"0":{"containerLeases":{"owner":"token"}}},"hcusInfo":{"0":{}}}`,
		`{"hcusStatus":{},"hcusInfo":{}} {}`,
	} {
		if _, err := decodeTrackerData(strings.NewReader(raw)); err == nil {
			t.Fatalf("accepted incomplete state %s", raw)
		}
	}
	if _, err := decodeTrackerData(strings.NewReader(`{"hcusStatus":{"0":{"containerIds":["old","old"]}},"hcusInfo":{"0":{}}}`)); err != nil {
		t.Fatalf("legacy state rejected: %v", err)
	}
}

func TestSameContainerIDInDifferentScopesUsesIndependentTokens(t *testing.T) {
	tracker, data := testTracker(t, true, map[int]hcu_status_t{0: {Accessibility: SHARED_ACCESS}})
	for _, tok := range []string{"scope-one", "scope-two"} {
		if _, err := tracker.ReserveHCUsWithToken("0", "same-id", tok); err != nil {
			t.Fatal(err)
		}
	}
	if reservationCount(data.HCUsStatus[0]) != 2 {
		t.Fatal("aliased owners")
	}
	if err := tracker.MakeHCUsExclusive("0"); err == nil {
		t.Fatal("two scoped owners treated as one")
	}
	if err := tracker.ReleaseReservation("same-id", "scope-one"); err != nil {
		t.Fatal(err)
	}
	if data.HCUsStatus[0].Reservations["scope-two"] != "same-id" || len(data.HCUsStatus[0].ContainerIds) != 1 {
		t.Fatal("released another scope")
	}
	if err := tracker.ReleaseHCUs("same-id"); err != nil {
		t.Fatal(err)
	}
	if reservationCount(data.HCUsStatus[0]) != 1 {
		t.Fatal("legacy hook removed scoped owner")
	}
}

func TestReservationTokenOwnerIsGlobalAcrossCards(t *testing.T) {
	tracker, data := testTracker(t, true, map[int]hcu_status_t{
		0: {Accessibility: SHARED_ACCESS},
		1: {Accessibility: SHARED_ACCESS},
	})
	tracker.parseHCUsList = func(hcus string) ([]int, []string, []string, error) {
		if hcus == "0" {
			return []int{0}, nil, nil, nil
		}
		return []int{1}, nil, nil, nil
	}
	if _, err := tracker.ReserveHCUsWithToken("0", "owner-a", "shared-token"); err != nil {
		t.Fatal(err)
	}
	if _, err := tracker.ReserveHCUsWithToken("1", "owner-b", "shared-token"); err == nil {
		t.Fatal("the same token was accepted for a different owner on another card")
	}
	if reservationCount(data.HCUsStatus[1]) != 0 {
		t.Fatal("cross-card token conflict partially reserved the target card")
	}
}
