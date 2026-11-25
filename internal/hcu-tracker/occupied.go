/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package hcuTracker

import (
	"fmt"
	"hcu-container-toolkit/internal/devices"
	"os"
)

// OccupiedBusIDs includes legacy reservations created before admission leases
// existed. Disabled policy does not turn an existing reservation into free space.
// Atomic rename makes this a complete snapshot; mutating callers additionally
// hold the host admission lock.
func OccupiedBusIDs() (map[string]bool, error) {
	if _, err := os.Stat(hcuTrackerFile); os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	data, err := readHCUTrackerFile()
	if err != nil {
		return nil, err
	}
	occupied := map[string]bool{}
	for idx, status := range data.HCUsStatus {
		if len(status.ContainerIds) == 0 {
			continue
		}
		info, ok := data.HCUsInfo[idx]
		if !ok {
			return nil, fmt.Errorf("missing identity for occupied HCU %d", idx)
		}
		bus := data.Buses[idx]
		if bus == "" {
			var err error
			bus, err = devices.BusForDRM(info.DrmDevices)
			if err != nil {
				return nil, err
			}
		}
		occupied[bus] = true
	}
	for bus, status := range data.Detached {
		if reservationCount(status) > 0 {
			occupied[bus] = true
		}
	}
	return occupied, nil
}
