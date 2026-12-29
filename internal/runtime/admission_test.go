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
	"reflect"
	"strings"
	"testing"
	"time"
)

type inventoryBackend struct {
	vhcu.Backend
	rows         []vhcu.VDeviceInfo
	rowsByDevice map[int][]vhcu.VDeviceInfo
	err          error
}

func (b inventoryBackend) ListVDevices(device int) ([]vhcu.VDeviceInfo, error) {
	if b.rowsByDevice != nil {
		return b.rowsByDevice[device], b.err
	}
	return b.rows, b.err
}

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
			err := checkAdmissionInventory("static", []string{"/runc"}, tc.whole, tc.virtual, inventoryBackend{rows: tc.rows, err: tc.queryErr}, physical, tc.states, tc.leases, tc.occupied)
			if (err != nil) != tc.wantErr {
				t.Fatalf("unexpected verdict %v", err)
			}
		})
	}
}

func TestVirtualOwnershipAdmission(t *testing.T) {
	const bus = "0000:81:00.0"
	scope := []string{"/runc", "--root", "/scope-A", "list", "--format", "json"}
	otherScope := []string{"/runc", "--root", "/scope-B", "list", "--format", "json"}
	physical := []vhcu.PhysicalDevice{{Index: 3, BusID: bus}, {Index: 9, BusID: "0000:82:00.0"}}
	virtual := []image.VirtualDevice{{Index: 7, BusID: bus, Identity: "config-A"}}
	backend := inventoryBackend{rows: []vhcu.VDeviceInfo{{Index: 7, DeviceIndex: 3}}}
	for _, tc := range []struct {
		name    string
		id      string
		scope   []string
		mutate  func(*vhcu.State)
		extra   *vhcu.State
		wantErr bool
	}{
		{name: "active owner", id: "owner", scope: scope},
		{name: "another container", id: "borrower", scope: scope, wantErr: true},
		{name: "same ID in another runtime", id: "owner", scope: otherScope, wantErr: true},
		{name: "unknown requesting runtime", id: "owner", wantErr: true},
		{name: "unknown recorded runtime", id: "owner", scope: scope, mutate: func(st *vhcu.State) { st.RuntimeCommand = nil }, wantErr: true},
		{name: "changed configuration", id: "owner", scope: scope, mutate: func(st *vhcu.State) { st.Identity = "replaced" }, wantErr: true},
		{name: "unknown configuration", id: "owner", scope: scope, mutate: func(st *vhcu.State) { st.Identity = "" }, wantErr: true},
		{name: "changed parent", id: "owner", scope: scope, mutate: func(st *vhcu.State) { st.PciBusID = "0000:82:00.0" }, wantErr: true},
		{name: "unknown parent", id: "owner", scope: scope, mutate: func(st *vhcu.State) { st.PciBusID = "" }, wantErr: true},
		{name: "creating owner", id: "owner", scope: scope, mutate: func(st *vhcu.State) { st.Phase = vhcu.PhaseCreating }, wantErr: true},
		{name: "pending owner", id: "owner", scope: scope, mutate: func(st *vhcu.State) { st.Phase = vhcu.PhasePending }, wantErr: true},
		{name: "releasing owner", id: "owner", scope: scope, mutate: func(st *vhcu.State) { st.Phase = vhcu.PhaseReleasing }, wantErr: true},
		{name: "unassigned candidate on another parent", id: "borrower", scope: scope, mutate: func(st *vhcu.State) {
			st.Phase, st.VdevIndex, st.PciBusID = vhcu.PhasePending, vhcu.Unset, "0000:82:00.0"
			st.Candidates = []int{7, 8}
		}, wantErr: true},
		{name: "unassigned pending parent", id: "borrower", scope: scope, mutate: func(st *vhcu.State) {
			st.Phase, st.VdevIndex = vhcu.PhasePending, vhcu.Unset
		}, wantErr: true},
		{name: "unassigned creating parent", id: "borrower", scope: scope, mutate: func(st *vhcu.State) {
			st.Phase, st.VdevIndex = vhcu.PhaseCreating, vhcu.Unset
		}, wantErr: true},
		{name: "unassigned parent without stable identity", id: "borrower", scope: scope, mutate: func(st *vhcu.State) {
			st.Phase, st.VdevIndex, st.PciBusID = vhcu.PhasePending, vhcu.Unset, ""
		}, wantErr: true},
		{name: "unassigned legacy parent cannot trust reordered driver index", id: "borrower", scope: scope, mutate: func(st *vhcu.State) {
			st.Phase, st.VdevIndex, st.DeviceIndex, st.PciBusID = vhcu.PhasePending, vhcu.Unset, 9, ""
		}, wantErr: true},
		{name: "unassigned unknown parent", id: "borrower", scope: scope, mutate: func(st *vhcu.State) {
			st.Phase, st.VdevIndex, st.DeviceIndex, st.PciBusID = vhcu.PhasePending, vhcu.Unset, 99, ""
		}, wantErr: true},
		{name: "static instance next to unrelated active allocation", id: "borrower", scope: scope, mutate: func(st *vhcu.State) { st.VdevIndex = 8 }},
		{name: "static instance next to known pending instance", id: "borrower", scope: scope, mutate: func(st *vhcu.State) { st.Phase, st.VdevIndex = vhcu.PhasePending, 8 }},
		{name: "static instance on another unresolved parent", id: "borrower", scope: scope, mutate: func(st *vhcu.State) {
			st.Phase, st.VdevIndex, st.DeviceIndex, st.PciBusID = vhcu.PhasePending, vhcu.Unset, 9, "0000:82:00.0"
		}},
		{name: "conflicting ownership records", id: "owner", scope: scope, extra: &vhcu.State{ContainerID: "another", Phase: vhcu.PhaseActive, VdevIndex: 7, PciBusID: bus}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &vhcu.State{ContainerID: "owner", RuntimeCommand: scope, Phase: vhcu.PhaseActive, DeviceIndex: 3, VdevIndex: 7, PciBusID: bus, Identity: "config-A"}
			if tc.mutate != nil {
				tc.mutate(st)
			}
			states := []*vhcu.State{st}
			if tc.extra != nil {
				states = append(states, tc.extra)
			}
			// An unrelated existing lease must survive a rejected request.
			store := &admission.Store{Dir: t.TempDir(), Timeout: time.Second}
			if err := store.WithLock(func(tx *admission.Transaction) error {
				_, _, err := tx.Acquire("existing", scope, []string{"0000:83:00.0"})
				return err
			}); err != nil {
				t.Fatal(err)
			}
			before, err := store.Leases()
			if err != nil {
				t.Fatal(err)
			}
			err = store.WithLock(func(tx *admission.Transaction) error {
				leases, err := tx.Leases()
				if err != nil {
					return err
				}
				if err := checkAdmissionInventory(tc.id, tc.scope, nil, virtual, backend, physical, states, leases, nil); err != nil {
					return err
				}
				_, _, err = tx.AcquireDevices(tc.id, tc.scope, nil, []admission.VirtualDevice{{Index: 7, BusID: bus, Identity: "config-A"}})
				return err
			})
			if (err != nil) != tc.wantErr {
				t.Fatalf("unexpected virtual access verdict: %v", err)
			}
			after, err := store.Leases()
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantErr && !reflect.DeepEqual(before, after) {
				t.Fatalf("rejected virtual access changed leases: before=%v after=%v", before, after)
			}
		})
	}
}

func TestVirtualOwnershipReplayAndStaticSharing(t *testing.T) {
	for _, dynamic := range []bool{false, true} {
		t.Run(map[bool]string{false: "static sharing", true: "dynamic owner replay"}[dynamic], func(t *testing.T) {
			const bus = "0000:81:00.0"
			scope := []string{"/runc", "--root", "/scope", "list", "--format", "json"}
			virtual := []image.VirtualDevice{{Index: 7, BusID: bus, Identity: "config-A"}}
			physical := []vhcu.PhysicalDevice{{Index: 3, BusID: bus}}
			backend := inventoryBackend{rows: []vhcu.VDeviceInfo{{Index: 7, DeviceIndex: 3}}}
			var states []*vhcu.State
			if dynamic {
				states = []*vhcu.State{{ContainerID: "owner", RuntimeCommand: scope, Phase: vhcu.PhaseActive, DeviceIndex: 3, VdevIndex: 7, PciBusID: bus, Identity: "config-A"}}
			}
			store := &admission.Store{Dir: t.TempDir(), Timeout: time.Second}
			var token string
			if err := store.WithLock(func(tx *admission.Transaction) error {
				for i, id := range []string{"owner", "owner", "another"} {
					if dynamic && i == 2 {
						break
					}
					leases, err := tx.Leases()
					if err != nil {
						return err
					}
					if err := checkAdmissionInventory(id, scope, nil, virtual, backend, physical, states, leases, nil); err != nil {
						return err
					}
					current, cleanup, err := reserveDeviceAccess(store, tx, &reservationTracker{}, id, scope, nil, []admission.VirtualDevice{{Index: 7, BusID: bus, Identity: "config-A"}})
					if err != nil {
						return err
					}
					if i == 0 {
						token = current
					} else if i == 1 {
						if current != token {
							t.Fatal("owner replay changed access lease token")
						}
						if err := cleanup(); err != nil {
							return err
						}
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			leases, err := store.Leases()
			wantCount := 2
			if dynamic {
				wantCount = 1
			}
			if err != nil || len(leases) != wantCount {
				t.Fatalf("wrong access leases after replay/sharing: %v %v", leases, err)
			}
		})
	}
}

func TestVirtualOwnershipRejectsMixedRequestAtomically(t *testing.T) {
	const bus = "0000:81:00.0"
	scope := []string{"/runc", "list", "--format", "json"}
	store := &admission.Store{Dir: t.TempDir(), Timeout: time.Second}
	states := []*vhcu.State{{ContainerID: "owner", RuntimeCommand: scope, Phase: vhcu.PhaseActive, DeviceIndex: 3, VdevIndex: 7, PciBusID: bus, Identity: "config-A"}}
	virtual := []image.VirtualDevice{{Index: 6, BusID: "0000:82:00.0", Identity: "external"}, {Index: 7, BusID: bus, Identity: "config-A"}}
	whole := []devices.Card{{BusID: "0000:83:00.0"}}
	physical := []vhcu.PhysicalDevice{{Index: 3, BusID: bus}, {Index: 9, BusID: "0000:82:00.0"}, {Index: 11, BusID: "0000:83:00.0"}}
	backend := inventoryBackend{rowsByDevice: map[int][]vhcu.VDeviceInfo{
		3: {{Index: 7, DeviceIndex: 3}},
		9: {{Index: 6, DeviceIndex: 9}},
	}}
	if err := store.WithLock(func(tx *admission.Transaction) error {
		_, _, err := tx.AcquireDevices("owner", scope, nil, []admission.VirtualDevice{{Index: 7, BusID: bus, Identity: "config-A"}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	before, err := store.Leases()
	if err != nil {
		t.Fatal(err)
	}
	err = store.WithLock(func(tx *admission.Transaction) error {
		leases, err := tx.Leases()
		if err != nil {
			return err
		}
		if err := checkAdmissionInventory("borrower", scope, whole, virtual, backend, physical, states, leases, nil); err != nil {
			return err
		}
		_, _, err = tx.AcquireDevices("borrower", scope, []string{whole[0].BusID}, []admission.VirtualDevice{{Index: 6, BusID: virtual[0].BusID, Identity: "external"}, {Index: 7, BusID: bus, Identity: "config-A"}})
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "dynamically owned") {
		t.Fatalf("foreign dynamic access was not rejected: %v", err)
	}
	after, err := store.Leases()
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("mixed rejected request changed leases: before=%v after=%v err=%v", before, after, err)
	}
}

type reservationTracker struct {
	selectors string
	hcuTracker.Interface
	tokens map[string]string
	fail   bool
}

func (t *reservationTracker) ReserveHCUsWithToken(selectors, id, token string) ([]int, error) {
	t.selectors = selectors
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
				_, release, err := reserveDeviceAccess(store, tx, tracker, "owner", []string{"/runc"}, []string{"0000:81:00.0"}, nil)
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
		first, _, err := reserveDeviceAccess(store, tx, tracker, "owner", nil, []string{"0000:81:00.0"}, nil)
		if err != nil {
			return err
		}
		again, cleanup, err := reserveDeviceAccess(store, tx, tracker, "owner", nil, []string{"0000:81:00.0"}, nil)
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
		_, release, err := reserveDeviceAccess(s, tx, tracker, "static", nil, nil, []admission.VirtualDevice{{Index: 7, BusID: "bus", Identity: "config"}})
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

func TestOriginalRollbackAfterReplayPreservesBothLedgers(t *testing.T) {
	store := &admission.Store{Dir: t.TempDir(), Timeout: time.Second}
	tracker := &reservationTracker{tokens: map[string]string{}}
	buses := []string{"0000:81:00.0", "0000:83:00.0"}
	var original func() error
	for i := range 2 {
		err := store.WithLock(func(tx *admission.Transaction) error {
			_, cleanup, err := reserveDeviceAccess(store, tx, tracker, "owner", []string{"/runc"}, buses, nil)
			if i == 0 {
				original = cleanup
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if tracker.selectors != strings.Join(buses, ",") {
			t.Fatalf("tracker did not receive physical BDFs: %s", tracker.selectors)
		}
	}
	if err := original(); err != nil {
		t.Fatal(err)
	}
	leases, err := store.Leases()
	if err != nil || len(leases) != 1 || leases[0].Token != tracker.tokens["owner"] {
		t.Fatalf("original rollback removed replayed reservation: %+v %v", leases, err)
	}
}
