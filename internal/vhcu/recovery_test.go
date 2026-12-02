/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package vhcu

import (
	"bytes"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/gofrs/flock"
	"hcu-container-toolkit/internal/admission"
)

func absentOwner(*State) (ContainerStatus, error) { return ContainerAbsent, nil }
func exitedCreator(*State) (bool, error)          { return false, nil }

func pendingAllocation(t *testing.T) (*Manager, *fakeBackend, *admission.Store, *State) {
	t.Helper()
	m, b, store := admittedManager(t)
	_, err := m.Allocate("owner", &Request{Cores: 30, MemMiB: 8192, RuntimeCommand: []string{"/runc", "--root", "/scope", "list", "--format", "json"}})
	if err != nil {
		t.Fatal(err)
	}
	st, err := m.states.Load("owner")
	if err != nil {
		t.Fatal(err)
	}
	st.Phase = PhasePending
	if err := m.states.Save(st); err != nil {
		t.Fatal(err)
	}
	return m, b, store, st
}

func TestResolveVerifiedPendingResumesGC(t *testing.T) {
	m, b, _, st := pendingAllocation(t)
	idx := st.VdevIndex
	before, _ := os.ReadFile(m.states.Path(st.ContainerID))
	conf, _ := os.ReadFile(m.confPath(idx))
	calls := 0
	probe := func(s *State) (ContainerStatus, error) {
		calls++
		if !reflect.DeepEqual(s.RuntimeCommand, st.RuntimeCommand) {
			t.Fatal("runtime scope changed")
		}
		for _, path := range []string{m.admissionStore.Dir + "/admission.lock", m.states.lockFile} {
			lock := flock.New(path)
			locked, err := lock.TryLock()
			if err != nil {
				return ContainerUnknown, err
			}
			if locked {
				_ = lock.Unlock()
				t.Fatal("recovery probe ran without admission/state lock")
			}
		}
		return ContainerAbsent, nil
	}
	preview, err := m.resolve(st.ContainerID, ResolveOptions{VdevIndex: &idx}, probe, exitedCreator)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(m.states.Path(st.ContainerID))
	if preview.Applied || preview.Action != "resume-release" || preview.Confirmation == "" || !bytes.Equal(before, after) || calls != 2 {
		t.Fatalf("preview mutated state or omitted checks: %+v calls=%d", preview, calls)
	}
	_, err = m.resolve(st.ContainerID, ResolveOptions{VdevIndex: &idx, Confirm: preview.Confirmation}, probe, exitedCreator)
	if err != nil {
		t.Fatal(err)
	}
	resolved, _ := m.states.Load(st.ContainerID)
	if resolved.Phase != PhaseReleasing || resolved.AllocationID != st.AllocationID || resolved.Identity != st.Identity {
		t.Fatalf("wrong recovered record: %+v", resolved)
	}
	current, _ := os.ReadFile(m.confPath(idx))
	if b.stopCalls != 0 || b.destroyCalls != 0 || !bytes.Equal(conf, current) {
		t.Fatal("recovery changed a driver resource")
	}
	result, err := m.GC(absentOwner)
	if err != nil || len(result.Released) != 1 || b.destroyCalls != 1 {
		t.Fatalf("recovered allocation did not reclaim: %+v %v", result, err)
	}
}

func TestResolveForgetDrainedPending(t *testing.T) {
	for _, known := range []bool{false, true} {
		t.Run(map[bool]string{true: "known index", false: "unresolved index"}[known], func(t *testing.T) {
			m, b, _, st := pendingAllocation(t)
			idx := st.VdevIndex
			delete(b.vdevs, idx) // Simulate independently confirmed driver absence.
			if !known {
				st.VdevIndex, st.Identity, st.Candidates = Unset, "", nil
				if err := m.states.Save(st); err != nil {
					t.Fatal(err)
				}
			}
			conf, _ := os.ReadFile(m.confPath(idx))
			preview, err := m.resolve(st.ContainerID, ResolveOptions{Forget: true}, absentOwner, exitedCreator)
			if err != nil || preview.Applied {
				t.Fatalf("preview failed: %+v %v", preview, err)
			}
			applied, err := m.resolve(st.ContainerID, ResolveOptions{Forget: true, Confirm: preview.Confirmation}, absentOwner, exitedCreator)
			if err != nil || !applied.Applied {
				t.Fatalf("forget failed: %+v %v", applied, err)
			}
			if state, err := m.states.Load(st.ContainerID); err != nil || state != nil {
				t.Fatalf("record not forgotten: %+v %v", state, err)
			}
			after, _ := os.ReadFile(m.confPath(idx))
			if !bytes.Equal(conf, after) || b.destroyCalls != 0 || b.stopCalls != 0 {
				t.Fatal("forget touched driver or configuration")
			}
		})
	}
}

func TestResolveRejectsUnverifiedRecovery(t *testing.T) {
	for _, name := range []string{
		"live owner", "stopped owner", "unknown owner", "probe error", "owner changes", "live creator", "unknown creator",
		"missing runtime scope", "changed identity", "changed boot", "changed resources", "unknown resources", "wrong parent", "unknown original identity", "wrong target",
		"driver failure", "no cards", "access lease", "whole lease", "legacy reservation", "conflicting state", "stale confirmation", "confirm other action",
		"forget existing instance", "forget unknown index on populated parent", "forget candidate on another card", "forget missing parent", "forget unknown parent with instances",
	} {
		t.Run(name, func(t *testing.T) {
			m, b, store, st := pendingAllocation(t)
			idx := st.VdevIndex
			opts := ResolveOptions{VdevIndex: &idx}
			probe, creator := ContainerProbe(absentOwner), exitedCreator
			switch name {
			case "live owner":
				probe = func(*State) (ContainerStatus, error) { return ContainerLive, nil }
			case "stopped owner":
				probe = func(*State) (ContainerStatus, error) { return ContainerStopped, nil }
			case "unknown owner":
				probe = func(*State) (ContainerStatus, error) { return ContainerUnknown, nil }
			case "probe error":
				probe = func(*State) (ContainerStatus, error) { return ContainerUnknown, errors.New("runtime failed") }
			case "owner changes":
				calls := 0
				probe = func(*State) (ContainerStatus, error) {
					calls++
					if calls == 1 {
						return ContainerAbsent, nil
					}
					return ContainerLive, nil
				}
			case "live creator":
				creator = func(*State) (bool, error) { return true, nil }
			case "unknown creator":
				creator = func(*State) (bool, error) { return false, errors.New("proc unknown") }
			case "missing runtime scope":
				st.RuntimeCommand = nil
			case "changed identity":
				if err := os.WriteFile(m.confPath(idx), []byte("replaced"), 0600); err != nil {
					t.Fatal(err)
				}
			case "changed boot":
				st.BootID = "old-boot"
			case "changed resources":
				b.vdevs[idx] = fakeVdev{dev: 0, cu: 36, mem: 4096}
			case "unknown resources":
				m.backend = unknownRecoveryResources{Backend: b}
			case "wrong parent":
				st.PciBusID = "0000:ff:00.0"
			case "unknown original identity":
				st.Identity = ""
			case "wrong target":
				idx = 99
			case "driver failure":
				b.listErr = errors.New("driver failed")
			case "no cards":
				b.devices = nil
			case "access lease", "whole lease":
				if err := store.WithLock(func(tx *admission.Transaction) error {
					if name == "whole lease" {
						_, _, err := tx.Acquire("whole", st.RuntimeCommand, []string{st.PciBusID})
						return err
					}
					_, _, err := tx.AcquireDevices("owner", st.RuntimeCommand, nil, []admission.VirtualDevice{{Index: idx, BusID: st.PciBusID, Identity: st.Identity}})
					return err
				}); err != nil {
					t.Fatal(err)
				}
			case "legacy reservation":
				m.allocator.legacyOccupied = func() (map[string]bool, error) { return map[string]bool{st.PciBusID: true}, nil }
			case "conflicting state":
				other := *st
				other.ContainerID = "other"
				if err := m.states.Save(&other); err != nil {
					t.Fatal(err)
				}
			case "stale confirmation", "confirm other action":
				preview, err := m.resolve(st.ContainerID, opts, absentOwner, exitedCreator)
				if err != nil {
					t.Fatal(err)
				}
				opts.Confirm = preview.Confirmation
				if name == "stale confirmation" {
					st.AllocationID = "replacement"
				} else {
					opts.Forget, opts.VdevIndex = true, nil
					delete(b.vdevs, st.VdevIndex)
				}
			case "forget existing instance":
				opts = ResolveOptions{Forget: true}
			case "forget unknown index on populated parent":
				opts = ResolveOptions{Forget: true}
				st.VdevIndex, st.Candidates = Unset, nil
			case "forget candidate on another card":
				opts = ResolveOptions{Forget: true}
				st.VdevIndex, st.Candidates = Unset, []int{idx}
				other := testCardN(1)
				b.devices = append(b.devices, other)
				b.vdevs[idx] = fakeVdev{dev: 1, cu: 36, mem: 8192}
			case "forget missing parent":
				opts = ResolveOptions{Forget: true}
				st.PciBusID = "0000:ff:00.0"
				delete(b.vdevs, idx)
			case "forget unknown parent with instances":
				opts = ResolveOptions{Forget: true}
				st.VdevIndex, st.Candidates, st.PciBusID = Unset, nil, ""
			}
			if err := m.states.Save(st); err != nil {
				t.Fatal(err)
			}
			before, _ := os.ReadFile(m.states.Path(st.ContainerID))
			leasesBefore, err := store.Leases()
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.resolve(st.ContainerID, opts, probe, creator)
			if err == nil {
				t.Fatal("unsafe recovery succeeded")
			}
			after, _ := os.ReadFile(m.states.Path(st.ContainerID))
			leasesAfter, readErr := store.Leases()
			if readErr != nil || !bytes.Equal(before, after) || !reflect.DeepEqual(leasesBefore, leasesAfter) || b.destroyCalls != 0 || b.stopCalls != 0 {
				t.Fatalf("rejected recovery mutated state or resources: %v", readErr)
			}
		})
	}
}

type unknownRecoveryResources struct{ Backend }

func (b unknownRecoveryResources) ListVDevices(dev int) ([]VDeviceInfo, error) {
	rows, err := b.Backend.ListVDevices(dev)
	for i := range rows {
		rows[i].ResourcesKnown = false
	}
	return rows, err
}

func TestResolveApplyRechecksLiveState(t *testing.T) {
	for _, change := range []string{"owner", "driver", "lease", "same allocation changed"} {
		t.Run(change, func(t *testing.T) {
			m, b, store, st := pendingAllocation(t)
			idx := st.VdevIndex
			opts := ResolveOptions{VdevIndex: &idx}
			preview, err := m.resolve(st.ContainerID, opts, absentOwner, exitedCreator)
			if err != nil {
				t.Fatal(err)
			}
			opts.Confirm = preview.Confirmation
			probe := ContainerProbe(absentOwner)
			switch change {
			case "owner":
				probe = func(*State) (ContainerStatus, error) { return ContainerLive, nil }
			case "driver":
				delete(b.vdevs, idx)
			case "lease":
				if err := store.WithLock(func(tx *admission.Transaction) error {
					_, _, err := tx.AcquireDevices("borrower", st.RuntimeCommand, nil, []admission.VirtualDevice{{Index: idx, BusID: st.PciBusID, Identity: st.Identity}})
					return err
				}); err != nil {
					t.Fatal(err)
				}
			case "same allocation changed":
				st.LastError = "changed after preview"
				if err := m.states.Save(st); err != nil {
					t.Fatal(err)
				}
			}
			before, _ := os.ReadFile(m.states.Path(st.ContainerID))
			if _, err := m.resolve(st.ContainerID, opts, probe, exitedCreator); err == nil {
				t.Fatal("confirmation bypassed live checks")
			}
			after, _ := os.ReadFile(m.states.Path(st.ContainerID))
			if !bytes.Equal(before, after) || b.destroyCalls != 0 {
				t.Fatal("failed apply changed state")
			}
		})
	}
}

func TestResolveUsesStableParentAcrossDriverReorder(t *testing.T) {
	m, b, _, st := pendingAllocation(t)
	idx := st.VdevIndex
	b.devices[0].Index = 9
	b.vdevs[idx] = fakeVdev{dev: 9, cu: st.ComputeUnits, mem: st.MemMiB}
	preview, err := m.resolve(st.ContainerID, ResolveOptions{VdevIndex: &idx}, absentOwner, exitedCreator)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.resolve(st.ContainerID, ResolveOptions{VdevIndex: &idx, Confirm: preview.Confirmation}, absentOwner, exitedCreator); err != nil {
		t.Fatal(err)
	}
	current, _ := m.states.Load(st.ContainerID)
	if current.DeviceIndex != 9 || current.PciBusID != st.PciBusID {
		t.Fatal("recovery followed the old numeric parent")
	}
}

func TestResolveMissingCreatorIsUnknown(t *testing.T) {
	m, _, _, st := pendingAllocation(t)
	idx := st.VdevIndex
	if _, err := m.Resolve(st.ContainerID, ResolveOptions{VdevIndex: &idx}, absentOwner); err == nil {
		t.Fatal("missing creator identity treated as exited")
	}
}

func TestForgetRecycledIndexAfterExternalRemoval(t *testing.T) {
	m, b, _, st := pendingAllocation(t)
	idx := st.VdevIndex
	if err := os.WriteFile(m.confPath(idx), []byte("replacement instance configuration"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.resolve(st.ContainerID, ResolveOptions{VdevIndex: &idx}, absentOwner, exitedCreator); err == nil {
		t.Fatal("adopted a recycled index")
	}
	delete(b.vdevs, idx)
	preview, err := m.resolve(st.ContainerID, ResolveOptions{Forget: true}, absentOwner, exitedCreator)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.resolve(st.ContainerID, ResolveOptions{Forget: true, Confirm: preview.Confirmation}, absentOwner, exitedCreator); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(m.confPath(idx))
	if err != nil || string(data) != "replacement instance configuration" {
		t.Fatal("forgotten record removed another instance's configuration")
	}
}
