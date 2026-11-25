/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package vhcu

import (
	"fmt"
	"strings"
)

// InspectionBackend does not require dynamic allocation to be enabled, root
// allocation checks, or a writable dynamic state directory. Only an explicitly
// unsupported virtual command permits legacy whole-card behavior without a
// virtual inventory; operational/query/parse errors fail closed.
func InspectionBackend(override string) (Backend, []PhysicalDevice, error) {
	path, _ := resolveHysmiPath(override)
	if path == "" {
		return nil, nil, fmt.Errorf("cannot check existing vHCUs: hy-smi not found")
	}
	backend := NewSmiBackend(path)
	cards, err := backend.PhysicalDevices()
	if err != nil {
		text := strings.ToLower(err.Error())
		if strings.Contains(text, "invalid choice: 'virtual'") || strings.Contains(text, "invalid choice: virtual") || strings.Contains(text, "virtual is not supported") {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("cannot inspect virtual devices: %w", err)
	}
	return backend, cards, nil
}
