/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

// Package devices resolves every whole-card selector into the same physical
// identity used by admission and mounting. Driver indices are not identities.
package devices

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"hcu-container-toolkit/internal/hyhcu"
)

var bdfPattern = regexp.MustCompile(`^[0-9a-fA-F]{4}:[0-9a-fA-F]{2}:[0-9a-fA-F]{2}\.[0-9a-fA-F]$`)

type Card struct {
	BusID      string
	TrackerIDs []int
	UUIDs      []string
}

func BusIDs() ([]string, error) {
	patterns := []string{"/sys/module/hy*cu/drivers/pci:hy*cu/[0-9a-fA-F][0-9a-fA-F][0-9a-fA-F][0-9a-fA-F]:*", "/sys/module/hy*cu/drivers/pci:amdgpu/[0-9a-fA-F][0-9a-fA-F][0-9a-fA-F][0-9a-fA-F]:*"}
	for _, pattern := range patterns {
		paths, err := filepath.Glob(pattern)
		if err != nil {
			return nil, err
		}
		if len(paths) == 0 {
			continue
		}
		var buses []string
		for _, path := range paths {
			buses = append(buses, strings.ToLower(filepath.Base(path)))
		}
		slices.Sort(buses)
		return slices.Compact(buses), nil
	}
	return nil, nil
}

// BusForDRM follows the actual sysfs relationship, including platform/XCP
// children, rather than assuming tracker and PCI enumeration orders coincide.
func BusForDRM(nodes []string) (string, error) {
	for _, node := range nodes {
		path, err := filepath.EvalSymlinks(filepath.Join("/sys/class/drm", filepath.Base(node), "device"))
		if err != nil {
			continue
		}
		for path != "/" && path != "." {
			if bdfPattern.MatchString(filepath.Base(path)) {
				return strings.ToLower(filepath.Base(path)), nil
			}
			path = filepath.Dir(path)
		}
	}
	return "", fmt.Errorf("cannot identify parent PCI device for DRM nodes %v", nodes)
}

func Catalog() ([]Card, error) {
	buses, err := BusIDs()
	if err != nil {
		return nil, err
	}
	infos, err := hyhcu.GetHYHCUs()
	if err != nil {
		return nil, err
	}
	uuids, err := hyhcu.GetUniqueIdToDeviceIndexMap()
	if err != nil {
		return nil, err
	}
	cards := make([]Card, len(buses))
	for i, bus := range buses {
		cards[i].BusID = bus
	}
	for id, info := range infos {
		bus, err := BusForDRM(info.DrmDevices)
		if err != nil {
			return nil, err
		}
		idx := slices.Index(buses, bus)
		if idx < 0 {
			return nil, fmt.Errorf("tracker device %d has unknown parent %s", id, bus)
		}
		cards[idx].TrackerIDs = append(cards[idx].TrackerIDs, id)
		for uuid, ids := range uuids {
			if slices.Contains(ids, id) {
				cards[idx].UUIDs = append(cards[idx].UUIDs, strings.ToLower(uuid))
			}
		}
	}
	for _, c := range cards {
		if len(c.TrackerIDs) == 0 {
			return nil, fmt.Errorf("no tracker identity for physical device %s", c.BusID)
		}
	}
	return cards, nil
}

// Resolve rejects the entire request if any selector is invalid. Indices are
// indices of the physical PCI catalog; ranges/UUID/BDF/all resolve identically.
func Resolve(selectors []string, cards []Card) ([]Card, error) {
	selected := map[int]bool{}
	var add func(string) error
	add = func(raw string) error {
		s := strings.ToLower(strings.TrimSpace(raw))
		switch s {
		case "all":
			for i := range cards {
				selected[i] = true
			}
			return nil
		case "none", "void", "":
			return nil
		}
		if n, err := strconv.Atoi(s); err == nil && n >= 0 && n < len(cards) {
			selected[n] = true
			return nil
		}
		if strings.Contains(s, "-") {
			parts := strings.Split(s, "-")
			if len(parts) == 2 {
				start, e1 := strconv.Atoi(parts[0])
				end, e2 := strconv.Atoi(parts[1])
				if e1 == nil && e2 == nil && start >= 0 && end >= start && end < len(cards) {
					for i := start; i <= end; i++ {
						selected[i] = true
					}
					return nil
				}
			}
		}
		found := false
		for i, c := range cards {
			if s == strings.ToLower(c.BusID) || slices.Contains(c.UUIDs, s) {
				selected[i] = true
				found = true
			}
		}
		if !found {
			return fmt.Errorf("unknown HCU selector %q", raw)
		}
		return nil
	}
	for _, s := range selectors {
		for _, part := range strings.Split(s, ",") {
			if err := add(part); err != nil {
				return nil, err
			}
		}
	}
	var result []Card
	for i, c := range cards {
		if selected[i] {
			result = append(result, c)
		}
	}
	return result, nil
}
