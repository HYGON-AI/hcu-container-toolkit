/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package vhcu

import (
	"hcu-container-toolkit/internal/admission"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func admittedManager(t *testing.T) (*Manager, *fakeBackend, *admission.Store) {
	m, b := testManager(t, newFakeBackend(testCard()))
	store := &admission.Store{Dir: filepath.Join(t.TempDir(), "admission"), Timeout: time.Second}
	m.admissionStore = store
	m.allocator.admissionStore = store
	m.allocator.legacyOccupied = func() (map[string]bool, error) { return map[string]bool{}, nil }
	return m, b, store
}
func TestWholeCardLeaseBlocksDynamicWithoutTrackerPolicy(t *testing.T) {
	m, b, store := admittedManager(t)
	if err := store.WithLock(func(tx *admission.Transaction) error {
		_, _, err := tx.Acquire("whole", nil, []string{testCard().BusID})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Allocate("dynamic", &Request{Cores: 30, MemMiB: 8192}); err == nil {
		t.Fatal("whole-card lease ignored")
	}
	if len(b.createCalls) != 0 {
		t.Fatal("driver mutated before admission rejection")
	}
}
func TestLegacySharedOccupancyBlocksDynamic(t *testing.T) {
	m, b, _ := admittedManager(t)
	m.allocator.legacyOccupied = func() (map[string]bool, error) { return map[string]bool{testCard().BusID: true}, nil }
	if _, err := m.Allocate("dynamic", &Request{Cores: 30, MemMiB: 8192}); err == nil {
		t.Fatal("legacy whole-card occupancy ignored")
	}
	if len(b.createCalls) != 0 {
		t.Fatal("driver mutated")
	}
}
func TestFullCardSelectionAndCommitShareAdmissionLock(t *testing.T) {
	m, b, store := admittedManager(t)
	selected := make(chan struct{})
	commit := make(chan struct{})
	started := make(chan struct{})
	result := make(chan error, 2)
	go func() {
		result <- store.WithLock(func(tx *admission.Transaction) error {
			alloc, err := m.AllocateInTransaction(tx, "whole", &Request{Cores: 100, MemMiB: 65536})
			if err != nil {
				return err
			}
			if !alloc.FullCard {
				t.Error("expected whole-card short circuit")
			}
			close(selected)
			<-commit
			_, _, err = tx.Acquire("whole", nil, []string{alloc.PciBusID})
			return err
		})
	}()
	<-selected
	go func() {
		close(started)
		_, err := m.Allocate("dynamic", &Request{Cores: 30, MemMiB: 8192})
		result <- err
	}()
	<-started
	select {
	case err := <-result:
		t.Fatalf("dynamic allocation escaped transaction: %v", err)
	case <-time.After(75 * time.Millisecond):
	}
	close(commit)
	errors := 0
	for range 2 {
		if err := <-result; err != nil {
			errors++
		}
	}
	if errors != 1 || len(b.createCalls) != 0 {
		t.Fatalf("conflicting allocations both admitted: errors=%d creates=%v", errors, b.createCalls)
	}
	// Replaying the same full-card owner reuses its lease instead of excluding itself.
	// A replay may carry a memory ask above the physical total: the original
	// whole-card lease already establishes the mount scope, and full-card
	// matching uses the same >= semantics as initial allocation.
	alloc, err := m.Allocate("whole", &Request{Cores: 100, MemMiB: 70000})
	if err != nil || !alloc.FullCard || !alloc.Reused {
		t.Fatalf("whole replay failed: %+v %v", alloc, err)
	}
}
func TestExpiredAdmissionTransactionIsRejected(t *testing.T) {
	m, _, store := admittedManager(t)
	var old *admission.Transaction
	if err := store.WithLock(func(tx *admission.Transaction) error { old = tx; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AllocateInTransaction(old, "a", &Request{Cores: 1, MemMiB: 1024}); err == nil {
		t.Fatal("expired transaction accepted")
	}
}

func TestDynamicDestroyPreservesStaticBorrowers(t *testing.T) {
	m, b, s := admittedManager(t)
	alloc, err := m.Allocate("owner", &Request{Cores: 30, MemMiB: 8192})
	if err != nil {
		t.Fatal(err)
	}
	var token string
	if err := s.WithLock(func(tx *admission.Transaction) error {
		l, _, err := tx.AcquireDevices("borrower", nil, nil, []admission.VirtualDevice{{Index: alloc.VdevIndex, BusID: alloc.PciBusID, Identity: "config"}})
		if err == nil {
			token = l.Token
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.ReleaseAllocation("owner", alloc.AllocationID); err == nil {
		t.Fatal("destroyed a borrowed instance")
	}
	if b.destroyCalls != 0 {
		t.Fatal("driver mutated despite active borrower")
	}
	if err := s.WithLock(func(tx *admission.Transaction) error { return tx.Release("borrower", token) }); err != nil {
		t.Fatal(err)
	}
	if err := m.ReleaseAllocation("owner", alloc.AllocationID); err != nil {
		t.Fatal(err)
	}
	if b.destroyCalls != 1 {
		t.Fatal("owned vdev not reclaimed after borrower release")
	}
}

func TestRollbackAfterDynamicReplay(t *testing.T) {
	m, b, store := admittedManager(t)
	req := &Request{MemMiB: 8192, RuntimeCommand: []string{"/runc"}}
	first, err := m.Allocate("owner", req)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := m.Allocate("owner", req)
	if err != nil || !replay.Reused || first.Generation == replay.Generation {
		t.Fatalf("missing replay protection: %+v %v", replay, err)
	}
	for _, a := range []*Allocation{first, replay} {
		if err := m.RollbackAllocation(nil, a); err != nil {
			t.Fatal(err)
		}
	}
	if b.destroyCalls != 0 {
		t.Fatal("failed create destroyed a reused allocation")
	}
	if err := m.ReleaseAllocation("owner", first.AllocationID); err != nil {
		t.Fatal(err)
	}
	if err := store.WithLock(func(tx *admission.Transaction) error {
		fresh, err := m.AllocateInTransaction(tx, "owner", req)
		if err != nil {
			return err
		}
		return m.RollbackAllocation(tx, fresh)
	}); err != nil {
		t.Fatal(err)
	}
	if b.destroyCalls != 2 {
		t.Fatalf("poststop and fresh rollback should both release, got %d", b.destroyCalls)
	}
}

func TestGCReleasesOnlyMatchingVirtualAccess(t *testing.T) {
	for _, status := range []ContainerStatus{ContainerStopped, ContainerAbsent} {
		m, b, store := admittedManager(t)
		req := &Request{MemMiB: 8192, RuntimeCommand: []string{"/runc", "list", "--format", "json"}}
		access := func(id string) error {
			st, err := m.states.Load(id)
			if err != nil || st == nil {
				t.Fatalf("missing state: %v", err)
			}
			return store.WithLock(func(tx *admission.Transaction) error {
				_, _, err := tx.AcquireDevices(id, st.RuntimeCommand, nil, []admission.VirtualDevice{{Index: st.VdevIndex, BusID: st.PciBusID, Identity: st.Identity}})
				return err
			})
		}
		first, err := m.Allocate("owner", req)
		if err != nil {
			t.Fatal(err)
		}
		if err = access("owner"); err != nil {
			t.Fatal(err)
		}
		if err = m.RollbackAllocation(nil, first); err != nil || b.destroyCalls != 0 {
			t.Fatalf("rollback ignored active access: %v", err)
		}
		probe := func(*State) (ContainerStatus, error) { return status, nil }
		b.destroyFails = m.destroyRetry
		if res, err := m.GC(probe); err != nil || len(res.Deferred) != 1 {
			t.Fatalf("failed destroy not retained: %+v %v", res, err)
		}
		if leases, err := store.Leases(); err != nil || len(leases) != 1 {
			t.Fatalf("lost lease during failed destroy: %v %v", leases, err)
		}
		// Fail the lease write after successful driver destruction. GC must
		// retain enough state to finish the cleanup without another destroy.
		blocked := filepath.Join(store.Dir, "leases.json.tmp")
		if err := os.Mkdir(blocked, 0700); err != nil {
			t.Fatal(err)
		}
		if res, err := m.GC(probe); err != nil || len(res.Deferred) != 1 || len(b.vdevs) != 0 {
			t.Fatalf("lease write failure lost cleanup state: %+v %v", res, err)
		}
		destroys := b.destroyCalls
		if err := os.Remove(blocked); err != nil {
			t.Fatal(err)
		}
		if res, err := m.GC(probe); err != nil || len(res.Released) != 1 || b.destroyCalls != destroys {
			t.Fatalf("GC retry: %+v %v", res, err)
		}
		if leases, err := store.Leases(); err != nil || len(leases) != 0 {
			t.Fatalf("stale lease after GC: %v %v", leases, err)
		}
		next, err := m.Allocate("next", req)
		if err != nil || next.VdevIndex != first.VdevIndex {
			t.Fatalf("index not reused: %+v %v", next, err)
		}
		if err = access("next"); err != nil {
			t.Fatal(err)
		}
	}
}
