/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package vhcu

import (
	"hcu-container-toolkit/internal/admission"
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
