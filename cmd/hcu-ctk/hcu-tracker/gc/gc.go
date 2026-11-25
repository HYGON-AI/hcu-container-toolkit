/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package gc

import (
	"fmt"
	"github.com/urfave/cli/v2"
	"hcu-container-toolkit/internal/admission"
	hcuTracker "hcu-container-toolkit/internal/hcu-tracker"
	"hcu-container-toolkit/internal/vhcu"
	"time"
)

func NewCommand() *cli.Command {
	return &cli.Command{Name: "gc", Usage: "Reconcile device access leases whose scoped OCI containers no longer exist", Action: func(c *cli.Context) error {
		tracker, err := hcuTracker.New()
		if err != nil {
			return err
		}
		return admission.Default().WithLock(func(tx *admission.Transaction) error {
			result, err := tx.Collect(2*time.Minute, func(l admission.Lease) (bool, error) {
				state, err := vhcu.ProbeRuntime(&vhcu.State{ContainerID: l.ContainerID, RuntimeCommand: l.RuntimeCommand})
				return state == vhcu.ContainerAbsent, err
			}, func(l admission.Lease) error {
				if len(l.BusIDs) == 0 {
					return nil
				}
				return tracker.ReleaseReservation(l.ContainerID, l.Token)
			})
			if err != nil {
				return err
			}
			for _, id := range result.Released {
				fmt.Fprintf(c.App.Writer, "Released %s\n", id)
			}
			for token, reason := range result.Deferred {
				fmt.Fprintf(c.App.Writer, "Preserved %s: %s\n", token, reason)
			}
			if len(result.Released) == 0 && len(result.Deferred) == 0 {
				fmt.Fprintln(c.App.Writer, "No device access leases to reclaim")
			}
			return nil
		})
	}}
}
