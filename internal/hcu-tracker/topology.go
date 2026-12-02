/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package hcuTracker

import (
	"fmt"
	"hcu-container-toolkit/internal/devices"
	"hcu-container-toolkit/internal/hyhcu"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

func reconcileCurrentTopology(data hcu_tracker_data_t) (hcu_tracker_data_t, error) {
	infos, err := hyhcu.GetHYHCUs()
	if err != nil {
		return data, err
	}
	current := map[int]hyhcu.DeviceInfo{}
	buses := map[int]string{}
	for idx, info := range infos {
		current[idx] = info
		bus, err := devices.BusForDRM(info.DrmDevices)
		if err != nil {
			return data, err
		}
		buses[idx] = bus
	}
	if len(data.Buses) == 0 && reflect.DeepEqual(data.HCUsInfo, current) {
		data.Buses = buses
	}
	uuids, err := hyhcu.GetUniqueIdToDeviceIndexMap()
	if err != nil {
		return data, err
	}
	return reconcileTopology(data, current, buses, uuids)
}

func rememberPolicies(data *hcu_tracker_data_t) {
	if data.Policies == nil {
		data.Policies = map[string]accessibility{}
	}
	current := map[string]accessibility{}
	for idx, status := range data.HCUsStatus {
		if bus := data.Buses[idx]; bus != "" {
			if status.Accessibility == EXCLUSIVE_ACCESS {
				current[bus] = EXCLUSIVE_ACCESS
			} else if _, ok := current[bus]; !ok {
				current[bus] = SHARED_ACCESS
			}
		}
	}
	for bus, policy := range current {
		data.Policies[bus] = policy
	}
}
func mergeReservations(a, b hcu_status_t) hcu_status_t {
	a = normalizedStatus(a)
	b = normalizedStatus(b)
	for _, id := range b.ContainerIds {
		if !slices.Contains(a.ContainerIds, id) {
			a.ContainerIds = append(a.ContainerIds, id)
		}
	}
	for token, id := range b.Reservations {
		a.Reservations[token] = id
	}
	return a
}

// Rebuild current index slots by stable PCI identity. Reservations on missing
// hardware remain detached and can still be released by their original token.
func reconcileTopology(data hcu_tracker_data_t, current map[int]hyhcu.DeviceInfo, buses map[int]string, uuids map[string][]int) (hcu_tracker_data_t, error) {
	rememberPolicies(&data)
	owners := map[string]hcu_status_t{}
	for bus, status := range data.Detached {
		owners[bus] = status
	}
	for idx, status := range data.HCUsStatus {
		bus := data.Buses[idx]
		if bus == "" {
			return data, fmt.Errorf("legacy tracker topology changed without stable identity for HCU %d; drain old containers and reset", idx)
		}
		owners[bus] = mergeReservations(owners[bus], status)
	}
	data.HCUsStatus = map[int]hcu_status_t{}
	for idx, info := range current {
		bus := buses[idx]
		if bus == "" {
			return data, fmt.Errorf("missing current physical identity for HCU %d", idx)
		}
		status := owners[bus]
		status.PartitionType = info.PartitionType
		status.Accessibility = data.Policies[bus]
		for uuid, ids := range uuids {
			if slices.Contains(ids, idx) {
				status.UUID = "0x" + strings.ToUpper(strings.TrimPrefix(uuid, "0x"))
				break
			}
		}
		data.HCUsStatus[idx] = status
	}
	data.Detached = map[string]hcu_status_t{}
	for bus, status := range owners {
		present := false
		for _, currentBus := range buses {
			if currentBus == bus {
				present = true
				break
			}
		}
		if !present && reservationCount(status) > 0 {
			data.Detached[bus] = status
		}
	}
	data.HCUsInfo = current
	data.Buses = buses
	return data, nil
}
func expandPhysicalIDs(data hcu_tracker_data_t, ids []int) []int {
	result := slices.Clone(ids)
	for _, idx := range ids {
		bus := data.Buses[idx]
		if bus == "" {
			continue
		}
		for other, parent := range data.Buses {
			if parent == bus && !slices.Contains(result, other) {
				result = append(result, other)
			}
		}
	}
	slices.Sort(result)
	return result
}

// Resolve every selector from the coordinated topology used for this update.
// In particular, never query a second enumeration for numeric indices or UUIDs.
func (t *hcu_tracker_t) resolveHCUsList(hcus string, data hcu_tracker_data_t) ([]int, []string, []string, error) {
	var ids []int
	var invalid, ranges []string
	for _, raw := range strings.Split(hcus, ",") {
		selector := strings.ToLower(strings.TrimSpace(raw))
		if selector == "all" {
			for idx := range data.HCUsStatus {
				ids = append(ids, idx)
			}
			continue
		}
		if strings.Contains(selector, ":") {
			found := false
			for idx, bus := range data.Buses {
				if _, present := data.HCUsStatus[idx]; present && strings.EqualFold(bus, selector) {
					ids = append(ids, idx)
					found = true
				}
			}
			if !found {
				invalid = append(invalid, raw)
			}
			continue
		}
		if strings.Contains(selector, "-") {
			parts := strings.Split(selector, "-")
			if len(parts) != 2 {
				ranges = append(ranges, raw)
				continue
			}
			start, e1 := strconv.Atoi(parts[0])
			end, e2 := strconv.Atoi(parts[1])
			if e1 != nil || e2 != nil || start < 0 || end < start {
				ranges = append(ranges, raw)
				continue
			}
			var selected []int
			for idx := range data.HCUsStatus {
				if idx >= start && idx <= end {
					selected = append(selected, idx)
				}
			}
			// Iterate the snapshot, not an unbounded user-supplied range.
			if len(selected) == 0 || end-start != len(selected)-1 {
				ranges = append(ranges, raw)
			} else {
				ids = append(ids, selected...)
			}
			continue
		}
		if strings.HasPrefix(selector, "0x") || (len(selector) > 8 && isHexSelector(selector)) {
			uuid := strings.TrimPrefix(selector, "0x")
			var matched []int
			bus := ""
			for idx, status := range data.HCUsStatus {
				if uuid != "" && strings.TrimPrefix(strings.ToLower(status.UUID), "0x") == uuid {
					parent := data.Buses[idx]
					if parent == "" || (bus != "" && !strings.EqualFold(bus, parent)) {
						return nil, nil, nil, fmt.Errorf("cannot identify a unique physical card for UUID %s", raw)
					}
					bus = parent
					matched = append(matched, idx)
				}
			}
			if len(matched) == 0 {
				invalid = append(invalid, raw)
			} else {
				ids = append(ids, matched...)
			}
			continue
		}
		idx, err := strconv.Atoi(selector)
		if _, present := data.HCUsStatus[idx]; err == nil && idx >= 0 && present {
			ids = append(ids, idx)
		} else {
			invalid = append(invalid, raw)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids), invalid, ranges, nil
}

func isHexSelector(value string) bool {
	if value == "" {
		return false
	}
	for _, c := range value {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
