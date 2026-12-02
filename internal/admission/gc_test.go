/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package admission

import (
	"errors"
	"testing"
	"time"
)

func TestCollectPreservesUnknownAndRechecksOwner(t *testing.T) {
	for _, scenario := range []string{"absent", "live", "unknown", "changed", "creator", "grace", "policy failure"} {
		t.Run(scenario, func(t *testing.T) {
			store := &Store{Dir: t.TempDir(), Timeout: time.Second}
			err := store.WithLock(func(tx *Transaction) error {
				if _, _, err := tx.Acquire("owner", []string{"/runc"}, []string{"bus"}); err != nil {
					return err
				}
				calls := 0
				released := false
				probe := func(Lease) (bool, error) {
					calls++
					switch scenario {
					case "live":
						return false, nil
					case "unknown":
						return false, errors.New("query failed")
					case "changed":
						return calls == 1, nil
					}
					return true, nil
				}
				grace := time.Duration(0)
				if scenario == "grace" {
					grace = time.Hour
				}
				_, err := tx.collect(grace, probe, func(Lease) error {
					if scenario == "policy failure" {
						return errors.New("write failed")
					}
					released = true
					return nil
				}, func(Lease) (bool, error) { return scenario == "creator", nil })
				if err != nil {
					return err
				}
				remaining, err := tx.Leases()
				if err != nil {
					return err
				}
				if scenario == "absent" {
					if !released || len(remaining) != 0 || calls != 2 {
						t.Fatal("absent owner not safely collected")
					}
				} else if released || len(remaining) != 1 {
					t.Fatal("uncertain owner was collected")
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
