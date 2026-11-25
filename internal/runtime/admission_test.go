/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package runtime

import (
	"errors"
	"hcu-container-toolkit/internal/admission"
	"hcu-container-toolkit/internal/config/image"
	"hcu-container-toolkit/internal/devices"
	hcuTracker "hcu-container-toolkit/internal/hcu-tracker"
	"hcu-container-toolkit/internal/vhcu"
	"testing"
	"time"
)

type inventoryBackend struct {
	vhcu.Backend
	rows []vhcu.VDeviceInfo
	err  error
}

func (b inventoryBackend) ListVDevices(int) ([]vhcu.VDeviceInfo, error) { return b.rows, b.err }

func TestAdmissionInventory(t *testing.T) {
	bus := "0000:81:00.0"
	whole := []devices.Card{{BusID: bus}}
	virtual := []image.VirtualDevice{{Index: 7, BusID: bus}}
	physical := []vhcu.PhysicalDevice{{Index: 3, BusID: bus}}
	instance := vhcu.VDeviceInfo{Index: 7, DeviceIndex: 3}
	for _, tc := range []struct {
		name     string
		whole    []devices.Card
		virtual  []image.VirtualDevice
		rows     []vhcu.VDeviceInfo
		leases   []admission.Lease
		states   []*vhcu.State
		occupied map[string]bool
		queryErr error
		wantErr  bool
	}{
		{name: "empty card whole", whole: whole},
		{name: "virtual access lease blocks whole after driver removal", whole: whole, leases: []admission.Lease{{VirtualDevices: []admission.VirtualDevice{{Index: 7, BusID: bus, Identity: "x"}}}}, wantErr: true},
		{name: "unmounted admin vdev blocks whole", whole: whole, rows: []vhcu.VDeviceInfo{instance}, wantErr: true},
		{name: "dynamic vdev blocks whole", whole: whole, rows: []vhcu.VDeviceInfo{instance}, states: []*vhcu.State{{PciBusID: bus, Phase: vhcu.PhaseActive}}, wantErr: true},
		{name: "pending creation blocks whole", whole: whole, states: []*vhcu.State{{PciBusID: bus, Phase: vhcu.PhasePending}}, wantErr: true},
		{name: "static vdev available", virtual: virtual, rows: []vhcu.VDeviceInfo{instance}},
		{name: "missing static vdev", virtual: virtual, wantErr: true},
		{name: "whole shared lease blocks static", virtual: virtual, rows: []vhcu.VDeviceInfo{instance}, leases: []admission.Lease{{BusIDs: []string{bus}}}, wantErr: true},
		{name: "legacy whole occupancy blocks static", virtual: virtual, rows: []vhcu.VDeviceInfo{instance}, occupied: map[string]bool{bus: true}, wantErr: true},
		{name: "mixed request", whole: whole, virtual: virtual, rows: []vhcu.VDeviceInfo{instance}, wantErr: true},
		{name: "driver query fails closed", whole: whole, queryErr: errors.New("driver failure"), wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkAdmissionInventory(tc.whole, tc.virtual, inventoryBackend{rows: tc.rows, err: tc.queryErr}, physical, tc.states, tc.leases, tc.occupied)
			if (err != nil) != tc.wantErr {
				t.Fatalf("unexpected verdict %v", err)
			}
		})
	}
}

type reservationTracker struct {
	hcuTracker.Interface
	tokens map[string]string
	fail   bool
}

func (t *reservationTracker) ReserveHCUsWithToken(_ string, id, token string) ([]int, error) {
	if t.fail {
		return nil, errors.New("exclusive conflict")
	}
	t.tokens[id] = token
	return []int{0}, nil
}
func (t *reservationTracker) ReleaseReservation(id, token string) error {
	if t.tokens[id] == token {
		delete(t.tokens, id)
	}
	return nil
}
func TestWholeReservationRollback(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "later construction failure", true: "policy failure"}[fail], func(t *testing.T) {
			store := &admission.Store{Dir: t.TempDir(), Timeout: time.Second}
			tracker := &reservationTracker{tokens: map[string]string{}, fail: fail}
			var cleanup func() error
			err := store.WithLock(func(tx *admission.Transaction) error {
				_, release, err := reserveWholeCards(store, tx, tracker, "owner", []string{"/runc"}, []string{"bus"}, []string{"0"})
				cleanup = release
				return err
			})
			if (err != nil) != fail {
				t.Fatalf("unexpected reserve: %v", err)
			}
			if cleanup != nil {
				if err := cleanup(); err != nil {
					t.Fatal(err)
				}
			}
			leases, err := store.Leases()
			if err != nil || len(leases) != 0 || len(tracker.tokens) != 0 {
				t.Fatalf("leaked reservation: %v %v %v", leases, tracker.tokens, err)
			}
		})
	}
}
func TestWholeReservationReplayRollbackPreservesOwner(t *testing.T) {
	store := &admission.Store{Dir: t.TempDir(), Timeout: time.Second}
	tracker := &reservationTracker{tokens: map[string]string{}}
	err := store.WithLock(func(tx *admission.Transaction) error {
		first, _, err := reserveWholeCards(store, tx, tracker, "owner", nil, []string{"bus"}, []string{"0"})
		if err != nil {
			return err
		}
		again, cleanup, err := reserveWholeCards(store, tx, tracker, "owner", nil, []string{"bus"}, []string{"0"})
		if err != nil {
			return err
		}
		if first != again {
			t.Fatal("replay changed token")
		}
		return cleanup()
	})
	if err != nil {
		t.Fatal(err)
	}
	leases, err := store.Leases()
	if err != nil || len(leases) != 1 || len(tracker.tokens) != 1 {
		t.Fatalf("replay rollback removed owner: %v %v", leases, err)
	}
}

func TestStaticAccessRollbackNeverTouchesTrackerOrDriver(t *testing.T) {
	s := &admission.Store{Dir: t.TempDir(), Timeout: time.Second}
	// Unimplemented tracker methods panic if static access calls into them.
	tracker := &reservationTracker{}
	var cleanup func() error
	if err := s.WithLock(func(tx *admission.Transaction) error {
		_, release, err := reserveDeviceAccess(s, tx, tracker, "static", nil, nil, nil, []admission.VirtualDevice{{Index: 7, BusID: "bus", Identity: "config"}})
		cleanup = release
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := cleanup(); err != nil {
		t.Fatal(err)
	}
	leases, err := s.Leases()
	if err != nil || len(leases) != 0 {
		t.Fatalf("leaked static lease %v %v", leases, err)
	}
}
