/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package hyhcu

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type sysfsFixture struct {
	DefaultFS
	root string
}

func (fs sysfsFixture) Glob(pattern string) ([]string, error) {
	if strings.HasPrefix(pattern, "/sys/") {
		pattern = filepath.Join(fs.root, pattern)
	}
	return filepath.Glob(pattern)
}

func TestTopologyIncludesBothPCIDrivers(t *testing.T) {
	fs := sysfsFixture{root: t.TempDir()}
	for i, driver := range []string{"pci:hyhcu/0000:81:00.0", "pci:amdgpu/0000:82:00.0", "pci:amdgpu/0000:81:00.0"} {
		render := []string{"128", "129", "128"}[i]
		drm := filepath.Join(fs.root, "sys/module/hyhcu/drivers", driver, "drm", "renderD"+render)
		node := filepath.Join(fs.root, "sys/class/kfd/kfd/topology/nodes", render)
		for _, dir := range []string{drm, node} {
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(node, "properties"), []byte("unique_id "+render+"\ndrm_render_minor "+render+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	infos, uuids, err := topologyWithFS(&fs)
	if err != nil || len(infos) != 2 || !slices.Equal(uuids["0x80"], []int{0}) || !slices.Equal(uuids["0x81"], []int{1}) {
		t.Fatalf("inconsistent PCI inventory: %+v %+v %v", infos, uuids, err)
	}
}
