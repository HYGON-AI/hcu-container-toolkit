/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package admission

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLeaseReplayScopeAndToken(t *testing.T) {
	store := &Store{Dir: t.TempDir(), Timeout: time.Second}
	err := store.WithLock(func(tx *Transaction) error {
		a, reused, err := tx.Acquire("owner", []string{"/runc", "--root", "/one"}, []string{"b", "a", "a"})
		if err != nil {
			return err
		}
		if reused {
			t.Fatal("first acquire reused")
		}
		same, reused, err := tx.Acquire("owner", a.RuntimeCommand, []string{"a", "b"})
		if err != nil {
			return err
		}
		if !reused || same.Token != a.Token {
			t.Fatal("not idempotent")
		}
		other, _, err := tx.Acquire("owner", []string{"/runc", "--root", "/two"}, []string{"a"})
		if err != nil {
			return err
		}
		if other.Token == a.Token {
			t.Fatal("runtime scopes aliased")
		}
		if err := tx.Release("owner", a.Token); err != nil {
			return err
		}
		newer, _, err := tx.Acquire("owner", a.RuntimeCommand, []string{"a", "b"})
		if err != nil {
			return err
		}
		if err := tx.Release("owner", a.Token); err != nil {
			return err
		}
		leases, err := tx.Leases()
		if err != nil {
			return err
		}
		if len(leases) != 2 || newer.Token == a.Token {
			t.Fatal("stale release removed new lease")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
func TestCorruptStateFailsClosed(t *testing.T) {
	s := &Store{Dir: t.TempDir(), Timeout: time.Second}
	if err := os.WriteFile(filepath.Join(s.Dir, "leases.json"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.WithLock(func(tx *Transaction) error { _, _, err := tx.Acquire("a", nil, []string{"bus"}); return err }); err == nil {
		t.Fatal("corruption accepted as empty pool")
	}
}
func TestIndependentStoreInstancesShareGlobalTransaction(t *testing.T) {
	a := &Store{Dir: t.TempDir(), Timeout: time.Second}
	b := &Store{Dir: a.Dir, Timeout: time.Second}
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 2)
	entered := make(chan struct{})
	go func() { done <- a.WithLock(func(*Transaction) error { close(started); <-release; return nil }) }()
	<-started
	go func() { done <- b.WithLock(func(*Transaction) error { close(entered); return nil }) }()
	select {
	case <-entered:
		t.Fatal("concurrent transaction entered critical section")
	case <-time.After(75 * time.Millisecond):
	}
	close(release)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

func TestVirtualAccessLeasesAreScopedAndBlockWholeCards(t *testing.T) {
	s := &Store{Dir: t.TempDir(), Timeout: time.Second}
	err := s.WithLock(func(tx *Transaction) error {
		v := []VirtualDevice{{Index: 7, BusID: "bus", Identity: "original"}}
		first, _, err := tx.AcquireDevices("same", []string{"/one"}, nil, v)
		if err != nil {
			return err
		}
		if _, _, err := tx.AcquireDevices("same", []string{"/two"}, nil, v); err != nil {
			return err
		}
		if _, _, err := tx.Acquire("whole", nil, []string{"bus"}); err == nil {
			t.Fatal("virtual lease did not block whole card")
		}
		if _, _, err := tx.AcquireDevices("changed", nil, nil, []VirtualDevice{{Index: 7, BusID: "bus", Identity: "replacement"}}); err == nil {
			t.Fatal("replaced index accepted")
		}
		if err := tx.Release("same", first.Token); err != nil {
			return err
		}
		leases, err := tx.Leases()
		if err != nil {
			return err
		}
		if len(leases) != 1 || len(leases[0].VirtualDevices) != 1 || Occupied(leases, "bus") {
			t.Fatal("scope isolation or whole-card classification failed")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestReleaseVirtualPreservesOtherDevices(t *testing.T) {
	store := &Store{Dir: t.TempDir(), Timeout: time.Second}
	if err := store.WithLock(func(tx *Transaction) error {
		devices := []VirtualDevice{{Index: 1, BusID: "one", Identity: "a"}, {Index: 2, BusID: "two", Identity: "b"}}
		lease, _, err := tx.AcquireDevices("owner", []string{"/runc"}, []string{"three"}, devices)
		if err != nil {
			return err
		}
		changed := devices[0]
		changed.Identity = "new"
		if err = tx.ReleaseVirtual("owner", lease.Token, changed); err == nil {
			t.Fatal("accepted a changed configuration")
		}
		if err = tx.ReleaseVirtual("owner", lease.Token, devices[0]); err != nil {
			return err
		}
		ls, err := tx.Leases()
		if err != nil {
			return err
		}
		if len(ls) != 1 || ls[0].Token != lease.Token || len(ls[0].VirtualDevices) != 1 || ls[0].VirtualDevices[0] != devices[1] || !Occupied(ls, "three") {
			t.Fatalf("mixed lease modified incorrectly: %+v", ls)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
