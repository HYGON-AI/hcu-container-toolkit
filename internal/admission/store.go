/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

// Package admission serializes whole-card access with virtual-device mutations.
// The lock is host-wide, independent of the dynamic allocator's configuration.
package admission

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

const DefaultDir = "/run/hcu-container-toolkit/admission"

// VirtualDevice records access, never permission to stop or destroy a vdev.
type VirtualDevice struct {
	Index    int    `json:"index"`
	BusID    string `json:"busID"`
	Identity string `json:"identity"`
}

type Lease struct {
	Generation     uint64          `json:"generation,omitempty"` // Incremented on each create replay.
	VirtualDevices []VirtualDevice `json:"virtualDevices,omitempty"`
	Token          string          `json:"token"`
	ContainerID    string          `json:"containerID"`
	RuntimeCommand []string        `json:"runtimeCommand"`
	BusIDs         []string        `json:"busIDs"`
	CreatedAt      time.Time       `json:"createdAt"`
	LeaseAt        time.Time       `json:"leaseAt"`
	BootID         string          `json:"bootID"`
	CreatorPID     int             `json:"creatorPID"`
	CreatorStart   string          `json:"creatorStart"`
}

type Store struct {
	Dir     string
	Timeout time.Duration
}

func Default() *Store { return &Store{Dir: DefaultDir, Timeout: 30 * time.Second} }

// Transaction is only valid inside WithLock. It must not escape the callback.
type Transaction struct {
	store  *Store
	active bool
}

func (s *Store) WithLock(fn func(*Transaction) error) error {
	if err := os.MkdirAll(s.Dir, 0700); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(s.Dir, "admission.lock"))
	deadline := time.Now().Add(s.Timeout)
	for {
		ok, err := lock.TryLock()
		if err != nil {
			return err
		}
		if ok {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for device admission lock")
		}
		time.Sleep(25 * time.Millisecond)
	}
	defer lock.Unlock()
	tx := &Transaction{store: s, active: true}
	defer func() { tx.active = false }()
	return fn(tx)
}
func (tx *Transaction) Valid() bool { return tx != nil && tx.active }

// Leases reads an atomic snapshot. Missing state means no leases; corruption is
// an error, never an empty resource pool. Admission decisions require WithLock.
func (s *Store) Leases() ([]Lease, error) {
	data, err := os.ReadFile(filepath.Join(s.Dir, "leases.json"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(bytes.TrimSpace(data), []byte("[")) {
		return nil, fmt.Errorf("invalid admission state: expected lease array")
	}
	var leases []Lease
	if err := json.Unmarshal(data, &leases); err != nil {
		return nil, fmt.Errorf("invalid admission state: %w", err)
	}
	tokens := map[string]bool{}
	for _, l := range leases {
		if len(l.Token) != 32 || l.ContainerID == "" || (len(l.BusIDs) == 0 && len(l.VirtualDevices) == 0) || tokens[l.Token] || l.CreatedAt.IsZero() || slices.Contains(l.BusIDs, "") {
			return nil, fmt.Errorf("invalid admission lease")
		}
		for _, v := range l.VirtualDevices {
			if v.Index < 0 || v.BusID == "" || v.Identity == "" {
				return nil, fmt.Errorf("invalid virtual access lease")
			}
		}
		tokens[l.Token] = true
	}
	return leases, nil
}
func (tx *Transaction) Leases() ([]Lease, error) {
	if !tx.Valid() {
		return nil, fmt.Errorf("inactive admission transaction")
	}
	return tx.store.Leases()
}
func (tx *Transaction) save(leases []Lease) error {
	if !tx.Valid() {
		return fmt.Errorf("inactive admission transaction")
	}
	data, err := json.MarshalIndent(leases, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(tx.store.Dir, "leases.json")
	f, err := os.OpenFile(path+".tmp", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		_ = os.Remove(path + ".tmp")
		return fmt.Errorf("persist admission leases: %v / %v", err, closeErr)
	}
	return os.Rename(path+".tmp", path)
}

// Acquire records one whole-card request, atomically across all requested cards.
// Policy and driver checks must complete under this transaction before calling.
func (tx *Transaction) Acquire(id string, runtime []string, buses []string) (*Lease, bool, error) {
	return tx.AcquireDevices(id, runtime, buses, nil)
}

// AcquireDevices records whole-card and virtual access in one owner lease.
// The caller must check policy, driver inventory and dynamic ownership under
// this transaction first. Static instances may have multiple access leases.
func (tx *Transaction) AcquireDevices(id string, runtime []string, buses []string, virtual []VirtualDevice) (*Lease, bool, error) {
	if id == "" || (len(buses) == 0 && len(virtual) == 0) || slices.Contains(buses, "") {
		return nil, false, fmt.Errorf("empty admission owner or device set")
	}
	virtual = slices.Clone(virtual)
	slices.SortFunc(virtual, func(a, b VirtualDevice) int {
		if n := strings.Compare(a.BusID, b.BusID); n != 0 {
			return n
		}
		return cmp.Compare(a.Index, b.Index)
	})
	virtual = slices.Compact(virtual)
	for _, v := range virtual {
		if v.Index < 0 || v.BusID == "" || v.Identity == "" || slices.Contains(buses, v.BusID) {
			return nil, false, fmt.Errorf("invalid or conflicting virtual access request")
		}
	}
	buses = slices.Clone(buses)
	slices.Sort(buses)
	buses = slices.Compact(buses)
	leases, err := tx.Leases()
	if err != nil {
		return nil, false, err
	}
	for _, l := range leases {
		for _, v := range l.VirtualDevices {
			if slices.Contains(buses, v.BusID) {
				return nil, false, fmt.Errorf("card %s has virtual access leases", v.BusID)
			}
		}
		for _, v := range virtual {
			if slices.Contains(l.BusIDs, v.BusID) {
				return nil, false, fmt.Errorf("card %s has whole-card access", v.BusID)
			}
			for _, old := range l.VirtualDevices {
				if old.Index == v.Index && (old.BusID != v.BusID || old.Identity != v.Identity) {
					return nil, false, fmt.Errorf("vHCU %d has an unreconciled access identity", v.Index)
				}
			}
		}
	}
	for i := range leases {
		l := &leases[i]
		if l.ContainerID == id && slices.Equal(l.RuntimeCommand, runtime) {
			if !slices.Equal(l.BusIDs, buses) || !slices.Equal(l.VirtualDevices, virtual) {
				return nil, false, fmt.Errorf("container already holds a different whole-card lease")
			}
			if err := tx.Refresh(l); err != nil {
				return nil, false, err
			}
			return l, true, nil
		}
	}
	token := make([]byte, 16)
	if _, err := rand.Read(token); err != nil {
		return nil, false, err
	}
	l := Lease{VirtualDevices: virtual, Token: hex.EncodeToString(token), ContainerID: id, RuntimeCommand: slices.Clone(runtime), BusIDs: buses, CreatedAt: time.Now().UTC()}
	l.LeaseAt = l.CreatedAt
	l.BootID = bootID()
	l.CreatorPID = os.Getpid()
	l.CreatorStart, _ = processStart(l.CreatorPID)
	if err := tx.save(append(leases, l)); err != nil {
		return nil, false, err
	}
	return &l, false, nil
}

// Release only removes this exact incarnation; delayed hooks cannot free a new
// lease for a reused container ID. Missing tokens are an idempotent no-op.
func (tx *Transaction) Release(id, token string) error {
	if token == "" {
		return fmt.Errorf("admission release requires a lease token")
	}
	leases, err := tx.Leases()
	if err != nil {
		return err
	}
	out := make([]Lease, 0, len(leases))
	for _, l := range leases {
		if l.ContainerID != id || l.Token != token {
			out = append(out, l)
		}
	}
	return tx.save(out)
}

// ReleaseVirtual removes just the destroyed instance. Other devices in the
// same lease retain their reservation and original poststop token.
func (tx *Transaction) ReleaseVirtual(id, token string, device VirtualDevice) error {
	leases, err := tx.Leases()
	if err != nil {
		return err
	}
	for i := range leases {
		l := &leases[i]
		if l.Token != token || l.ContainerID != id {
			continue
		}
		idx := slices.Index(l.VirtualDevices, device)
		if idx < 0 {
			return fmt.Errorf("virtual lease identity changed for vHCU %d", device.Index)
		}
		l.VirtualDevices = slices.Delete(l.VirtualDevices, idx, idx+1)
		if len(l.VirtualDevices) == 0 && len(l.BusIDs) == 0 {
			leases = slices.Delete(leases, i, i+1)
		}
		return tx.save(leases)
	}
	return nil
}

func Occupied(leases []Lease, bus string) bool {
	for _, l := range leases {
		if slices.Contains(l.BusIDs, bus) {
			return true
		}
	}
	return false
}

func (tx *Transaction) BelongsTo(s *Store) bool {
	return tx.Valid() && s != nil && filepath.Clean(tx.store.Dir) == filepath.Clean(s.Dir)
}
