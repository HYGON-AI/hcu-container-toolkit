/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package runtime

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hcu-container-toolkit/internal/admission"
	"hcu-container-toolkit/internal/config"
	"hcu-container-toolkit/internal/config/image"
	"hcu-container-toolkit/internal/discover"
	"hcu-container-toolkit/internal/edits"
	"hcu-container-toolkit/internal/logger"
	"hcu-container-toolkit/internal/modifier"
	"hcu-container-toolkit/internal/oci"
	"hcu-container-toolkit/internal/vhcu"

	"github.com/opencontainers/runtime-spec/specs-go"
)

type failModifier struct{ err error }

func (m failModifier) Modify(*specs.Spec) error { return m.err }

func TestCreateErrorsRunScopedCleanup(t *testing.T) {
	for _, stage := range []string{"modify", "flush", "exec", "success"} {
		t.Run(stage, func(t *testing.T) {
			cause := errors.New(stage + " failed")
			cleanupErr := errors.New("cleanup deferred")
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(`{"process":{"env":[]}}`), 0600); err != nil {
				t.Fatal(err)
			}
			spec := oci.NewFileSpec(path)
			low := &oci.RuntimeMock{ExecFunc: func([]string) error {
				if stage == "exec" {
					return cause
				}
				return nil
			}}
			var modifierErr error
			if stage == "modify" {
				modifierErr = cause
			}
			modifier := failModifier{err: modifierErr}
			if stage == "flush" {
				// Inject a spec write failure after successful loading/modification.
				spec = &oci.SpecMock{
					LoadFunc:   func() (*specs.Spec, error) { return &specs.Spec{}, nil },
					ModifyFunc: func(oci.SpecModifier) error { return nil },
					FlushFunc:  func() error { return cause },
				}
			}
			calls := 0
			r := allocationRuntime{Runtime: oci.NewModifyingRuntimeWrapper(&logger.NullLogger{}, low, spec, modifier), rollback: func() error { calls++; return cleanupErr }}
			err := r.Exec([]string{"runtime", "create", "owner"})
			if stage == "success" {
				if err != nil || calls != 0 {
					t.Fatalf("successful create rolled back: %v calls=%d", err, calls)
				}
			} else {
				if err == nil || calls != 1 || !errors.Is(err, cleanupErr) {
					t.Fatalf("create failure did not retain cleanup result: %v calls=%d", err, calls)
				}
			}
		})
	}
}

func TestInvalidDynamicRequestsFailBeforeDriverAccess(t *testing.T) {
	cfg, err := config.GetDefault()
	if err != nil {
		t.Fatal(err)
	}
	for _, env := range [][]string{
		{"HCU_VHCU_MEM=4096", "HCU_VHCU_DEVICE=0,1"},
		{"HCU_VHCU_MEM=4096", "HCU_VHCU_DEVICE=0000:81:00.0"},
		{"HCU_VHCU_MEM=4096", "VHCU_VISIBLE_DEVICES=0"},
		{"HCU_VHCU_MEM=4096", "MIG_VISIBLE_DEVICES=MIG-abc"},
	} {
		spec := &specs.Spec{Process: &specs.Process{Env: env}}
		m, cleanup, err := newVHCUModifier(&logger.NullLogger{}, cfg, spec, "owner", nil)
		if err == nil || m != nil || cleanup != nil {
			t.Fatalf("invalid request was not rejected before allocation: %v", env)
		}
		if strings.Contains(err.Error(), "hy-smi") {
			t.Fatalf("invalid request reached driver: %v", err)
		}
	}
	m, cleanup, err := newVHCUModifier(&logger.NullLogger{}, cfg, &specs.Spec{Process: &specs.Process{}}, "owner", nil)
	if err != nil || m != nil || cleanup != nil {
		t.Fatal("non-dynamic request should be a no-op")
	}
}

func TestDynamicReleaseHookRequiresExecutableCTK(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hcu-ctk")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := dynamicVHCUHookPath(&logger.NullLogger{}, path); err == nil {
		t.Fatal("non-executable release hook accepted")
	}
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	resolved, err := dynamicVHCUHookPath(&logger.NullLogger{}, path)
	if err != nil || resolved != path {
		t.Fatalf("wrong release executable: %s %v", resolved, err)
	}
	t.Setenv("PATH", filepath.Dir(path))
	resolved, err = dynamicVHCUHookPath(&logger.NullLogger{}, "/usr/bin/hcu-cdi-hook")
	if err != nil || resolved != path {
		t.Fatalf("CDI executable incorrectly used for vhcu release: %s %v", resolved, err)
	}
}

func TestDynamicBundleReplayRequiresOriginalLease(t *testing.T) {
	for _, full := range []bool{false, true} {
		t.Run(map[bool]string{false: "virtual", true: "whole"}[full], func(t *testing.T) {
			cfg, err := config.GetDefault()
			if err != nil {
				t.Fatal(err)
			}
			cfg.HCUContainerRuntimeConfig.VHCU.StateDir = t.TempDir()
			const path = "/usr/bin/hcu-ctk"
			cfg.HCUCTKConfig.Path = path
			const bus = "0000:81:00.0"
			scope := []string{"/runc", "--root", "/scope", "list", "--format", "json"}
			store := &admission.Store{Dir: t.TempDir(), Timeout: time.Second}
			err = store.WithLock(func(tx *admission.Transaction) error {
				var buses []string
				var virtual []admission.VirtualDevice
				if full {
					buses = []string{bus}
				} else {
					virtual = []admission.VirtualDevice{{Index: 3, BusID: bus, Identity: "original"}}
					states := vhcu.NewStateStore(cfg.HCUContainerRuntimeConfig.VHCU.StateDir, "", time.Second)
					if err := states.Save(&vhcu.State{ContainerID: "owner", RuntimeCommand: scope, Phase: vhcu.PhaseActive, VdevIndex: 3, PciBusID: bus, Identity: "original", AllocationID: "allocation"}); err != nil {
						return err
					}
				}
				lease, _, err := tx.AcquireDevices("owner", scope, buses, virtual)
				if err != nil {
					return err
				}
				log := &logger.NullLogger{}
				vm, err := modifier.NewVHCUModifier(log, &vhcu.Allocation{ContainerID: "owner", AllocationID: "allocation", VdevIndex: 3, FullCard: full, PciBusID: bus}, path)
				if err != nil {
					return err
				}
				hook := discover.CreateTrackHook(path, "owner", lease.Token)
				track, err := edits.NewSpecEdits(log, &hook)
				if err != nil {
					return err
				}
				bundle := filepath.Join(t.TempDir(), "config.json")
				if err := os.WriteFile(bundle, []byte(`{"process":{"env":["HCU_VHCU_MEM=8192","HCU_VHCU_CORES=100"]}}`), 0600); err != nil {
					return err
				}
				spec := oci.NewFileSpec(bundle)
				for range 2 {
					if _, err := spec.Load(); err != nil {
						return err
					}
					if err := spec.Modify(modifier.List{vm, track}); err != nil {
						return err
					}
					if err := spec.Flush(); err != nil {
						return err
					}
				}
				raw, err := spec.Load()
				if err != nil {
					return err
				}
				if got := len(raw.Hooks.Poststop); got != 1+len(virtual) {
					t.Fatalf("duplicated cleanup hooks: %+v", raw.Hooks.Poststop)
				}
				img, err := image.NewDTKImageFromSpec(raw)
				if err != nil {
					return err
				}
				req, err := parseVHCURequest(img, raw.Hooks, cfg, "owner", scope, tx)
				if err != nil || req == nil || req.MemMiB != 8192 || req.Cores != 100 {
					t.Fatalf("bundle replay failed: %+v %v", req, err)
				}
				if _, err := parseVHCURequest(img, raw.Hooks, cfg, "owner", []string{"/other"}, tx); err == nil {
					t.Fatal("wrong scope accepted")
				}
				if _, err := parseVHCURequest(img, nil, cfg, "owner", scope, tx); err == nil {
					t.Fatal("missing hook accepted")
				}
				for _, h := range raw.Hooks.Poststop {
					saved := h.Args[4]
					h.Args[4] = "stale"
					if _, err := parseVHCURequest(img, raw.Hooks, cfg, "owner", scope, tx); err == nil {
						t.Fatal("stale hook accepted")
					}
					h.Args[4] = saved
				}
				if err := tx.Release("owner", lease.Token); err != nil {
					return err
				}
				if _, err := parseVHCURequest(img, raw.Hooks, cfg, "owner", scope, tx); err == nil {
					t.Fatal("expired lease accepted")
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSwarmConflictOnlyForConfiguredResource(t *testing.T) {
	cfg, err := config.GetDefault()
	if err != nil {
		t.Fatal(err)
	}
	cfg.SwarmResource = "DOCKER_RESOURCE_CUSTOM"
	cfg.HCUContainerRuntimeConfig.VHCU.Enabled = false
	for key, want := range map[string]string{"DOCKER_RESOURCE_CUSTOM": "cannot be combined", "DOCKER_RESOURCE_LICENSE": "disabled in config"} {
		spec := &specs.Spec{Process: &specs.Process{Env: []string{"HCU_VHCU_MEM=1024", key + "=1"}}}
		_, _, err := newVHCUModifier(&logger.NullLogger{}, cfg, spec, "owner", nil)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("resource %s: got %v", key, err)
		}
	}
}
