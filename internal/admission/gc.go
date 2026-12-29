/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package admission

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

func bootID() string {
	data, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
func processStart(pid int) (string, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return "", err
	}
	text := string(data)
	end := strings.LastIndex(text, ") ")
	if end < 0 {
		return "", fmt.Errorf("invalid creator process stat")
	}
	fields := strings.Fields(text[end+2:])
	if len(fields) <= 19 {
		return "", fmt.Errorf("incomplete creator process stat")
	}
	return fields[19], nil
}
func creatorAlive(l Lease) (bool, error) {
	current := bootID()
	if l.BootID == "" || current == "" || l.CreatorStart == "" || l.CreatorPID <= 0 {
		return false, fmt.Errorf("lease has no reliable creator identity")
	}
	if current != l.BootID {
		return false, nil
	}
	start, err := processStart(l.CreatorPID)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return start == l.CreatorStart, nil
}

// Refresh protects a replayed lease while its new create is in flight.
func (tx *Transaction) Refresh(l *Lease) error {
	leases, err := tx.Leases()
	if err != nil {
		return err
	}
	for i := range leases {
		if leases[i].Token != l.Token {
			continue
		}
		leases[i].Generation++
		leases[i].LeaseAt = time.Now().UTC()
		leases[i].CreatorPID = os.Getpid()
		leases[i].BootID = bootID()
		leases[i].CreatorStart, _ = processStart(os.Getpid())
		*l = leases[i]
		return tx.save(leases)
	}
	return fmt.Errorf("cannot refresh missing admission lease")
}

type GCResult struct {
	Released []string
	Deferred map[string]string
}

// Collect only releases leases with an absent OCI owner in the exact recorded
// runtime scope. Stopped-but-not-deleted containers retain their reservation.
// probe must treat errors and incomplete runtime lists as unknown, not absence.
func (tx *Transaction) Collect(grace time.Duration, probe func(Lease) (bool, error), releasePolicy func(Lease) error) (*GCResult, error) {
	return tx.collect(grace, probe, releasePolicy, creatorAlive)
}
func (tx *Transaction) collect(grace time.Duration, probe func(Lease) (bool, error), releasePolicy func(Lease) error, creator func(Lease) (bool, error)) (*GCResult, error) {
	result := &GCResult{Deferred: map[string]string{}}
	leases, err := tx.Leases()
	if err != nil {
		return nil, err
	}
	for _, l := range leases {
		at := l.LeaseAt
		if at.IsZero() {
			at = l.CreatedAt
		}
		if time.Since(at) < grace {
			result.Deferred[l.Token] = "create grace period"
			continue
		}
		alive, err := creator(l)
		if err != nil || alive {
			result.Deferred[l.Token] = "creator live or unknown"
			continue
		}
		absent, err := probe(l)
		if err != nil || !absent {
			result.Deferred[l.Token] = "runtime owner live or unknown"
			continue
		}
		// Re-query immediately before committing cleanup under admission lock.
		absent, err = probe(l)
		if err != nil || !absent {
			result.Deferred[l.Token] = "runtime owner changed or unknown"
			continue
		}
		if err := releasePolicy(l); err != nil {
			result.Deferred[l.Token] = err.Error()
			continue
		}
		if err := tx.Release(l.ContainerID, l.Token); err != nil {
			return result, err
		}
		result.Released = append(result.Released, l.ContainerID+"/"+strconv.Quote(l.Token))
	}
	return result, nil
}
