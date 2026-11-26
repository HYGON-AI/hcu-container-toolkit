/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package runtime

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"hcu-container-toolkit/internal/admission"
	"hcu-container-toolkit/internal/config"
	"hcu-container-toolkit/internal/config/image"
	"hcu-container-toolkit/internal/devices"
	hcuTracker "hcu-container-toolkit/internal/hcu-tracker"
	"hcu-container-toolkit/internal/logger"
	"hcu-container-toolkit/internal/vhcu"
)

func prepareAdmission(cfg *config.Config, img image.DTK, tx *admission.Transaction, scope []string) (image.DTK, func() error, error) {
	selectors := img.DevicesFromEnvvars(image.EnvVarHCUVisibleDevices, image.EnvVarNvidiaVisibleDevices).List()
	if !hasWholeRequest(selectors) && img.Getenv(image.EnvVarVHCUVisibleDevices) == "" {
		return img.WithWholeDevices(nil, ""), nil, nil
	}
	if !tx.Valid() {
		return img, nil, fmt.Errorf("device request requires admission transaction")
	}
	catalog, err := devices.Catalog()
	if err != nil {
		return img, nil, err
	}
	whole, err := devices.Resolve(selectors, catalog)
	if err != nil {
		return img, nil, err
	}
	virtual, err := img.ResolveVHCUDevices()
	if err != nil {
		return img, nil, err
	}
	if len(whole) == 0 && len(virtual) == 0 {
		return img.WithWholeDevices(nil, ""), nil, nil
	}
	backend, physical, err := vhcu.InspectionBackend(cfg.HCUContainerRuntimeConfig.VHCU.HysmiPath)
	if err != nil {
		return img, nil, err
	}
	leases, err := tx.Leases()
	if err != nil {
		return img, nil, err
	}
	occupied, err := hcuTracker.OccupiedBusIDs()
	if err != nil {
		return img, nil, err
	}
	states, err := vhcu.NewStateStore(cfg.HCUContainerRuntimeConfig.VHCU.StateDir, "", time.Second).List()
	if err != nil {
		return img, nil, err
	}
	if err := checkAdmissionInventory(img.ContainerId, scope, whole, virtual, backend, physical, states, leases, occupied); err != nil {
		return img, nil, err
	}
	var buses, ids []string
	for _, c := range whole {
		buses = append(buses, c.BusID)
		for _, idx := range c.TrackerIDs {
			ids = append(ids, strconv.Itoa(idx))
		}
	}

	if _, err := dynamicVHCUHookPath(&logger.NullLogger{}, cfg.HCUCTKConfig.Path); err != nil {
		return img, nil, err
	}
	tracker, err := hcuTracker.New()
	if err != nil {
		return img, nil, err
	}
	var access []admission.VirtualDevice
	for _, v := range virtual {
		access = append(access, admission.VirtualDevice{Index: v.Index, BusID: v.BusID, Identity: v.Identity})
	}
	token, cleanup, err := reserveDeviceAccess(admission.Default(), tx, tracker, img.ContainerId, scope, buses, ids, access)
	if err != nil {
		return img, nil, err
	}
	return img.WithVirtualDevices(virtual).WithWholeDevices(buses, token), cleanup, nil
}

// reserveWholeCards commits both ledgers and binds rollback to this attempt's
// token. Keeping this independent of hardware inspection also lets tests drive
// construction failures and cleanup after the admission transaction has ended.
func reserveWholeCards(store *admission.Store, tx *admission.Transaction, tracker hcuTracker.Interface, id string, scope, buses, ids []string) (string, func() error, error) {
	return reserveDeviceAccess(store, tx, tracker, id, scope, buses, ids, nil)
}
func reserveDeviceAccess(store *admission.Store, tx *admission.Transaction, tracker hcuTracker.Interface, id string, scope, buses, ids []string, virtual []admission.VirtualDevice) (string, func() error, error) {
	if !tx.BelongsTo(store) {
		return "", nil, fmt.Errorf("whole-card reservation requires its admission transaction")
	}
	lease, reused, err := tx.AcquireDevices(id, scope, buses, virtual)
	if err != nil {
		return "", nil, err
	}
	// Rollback uses this exact lease token, and never tears down a reused lease.
	cleanup := func() error {
		if reused {
			return nil
		}
		release := func(active *admission.Transaction) error {
			if len(ids) > 0 {
				if err := tracker.ReleaseReservation(id, lease.Token); err != nil {
					return err
				}
			}
			return active.Release(id, lease.Token)
		}
		if tx.Valid() {
			return release(tx)
		}
		return store.WithLock(release)
	}
	if len(ids) > 0 {
		if _, err := tracker.ReserveHCUsWithToken(strings.Join(ids, ","), id, lease.Token); err != nil {
			return "", nil, errors.Join(err, cleanup())
		}
	}
	return lease.Token, cleanup, nil
}

// checkAdmissionInventory is shared by real admission and deterministic tests.
// The caller holds admission for this complete inventory/check/commit sequence.
func checkAdmissionInventory(id string, scope []string, whole []devices.Card, virtual []image.VirtualDevice, backend vhcu.Backend, physical []vhcu.PhysicalDevice, states []*vhcu.State, leases []admission.Lease, occupied map[string]bool) error {
	byBus := map[string]int{}
	for _, p := range physical {
		if p.BusID == "" {
			return fmt.Errorf("cannot map driver device %d to a physical card", p.Index)
		}
		if _, ok := byBus[p.BusID]; ok {
			return fmt.Errorf("ambiguous physical identity %s", p.BusID)
		}
		byBus[p.BusID] = p.Index
	}
	queried := map[string][]vhcu.VDeviceInfo{}
	query := func(bus string) ([]vhcu.VDeviceInfo, error) {
		if rows, ok := queried[bus]; ok {
			return rows, nil
		}
		idx, ok := byBus[bus]
		if !ok {
			return nil, fmt.Errorf("no driver identity for card %s", bus)
		}
		rows, err := backend.ListVDevices(idx)
		if err != nil {
			return nil, err
		}
		for _, v := range rows {
			if v.DeviceIndex != idx {
				return nil, fmt.Errorf("inconsistent vHCU parent for instance %d", v.Index)
			}
		}
		queried[bus] = rows
		return rows, nil
	}
	for _, c := range whole {
		for _, l := range leases {
			for _, v := range l.VirtualDevices {
				if v.BusID == c.BusID {
					return fmt.Errorf("card %s has virtual access lease %s", c.BusID, l.Token)
				}
			}
		}
		if backend != nil {
			rows, err := query(c.BusID)
			if err != nil {
				return err
			}
			if len(rows) > 0 {
				return fmt.Errorf("physical card %s has existing vHCUs; whole-card access denied", c.BusID)
			}
		}
		for _, st := range states {
			bus := allocationBusID(st, physical)
			if bus == "" {
				return fmt.Errorf("cannot identify parent of pending virtual allocation %s", st.ContainerID)
			}
			if bus == c.BusID {
				return fmt.Errorf("card %s has unreconciled virtual allocation %s (%s)", c.BusID, st.ContainerID, st.Phase)
			}
		}
	}
	for _, v := range virtual {
		if backend == nil {
			return fmt.Errorf("virtual-device inspection is unsupported")
		}
		if slices.ContainsFunc(whole, func(c devices.Card) bool { return c.BusID == v.BusID }) {
			return fmt.Errorf("cannot request physical card %s and its vHCU together", v.BusID)
		}
		if admission.Occupied(leases, v.BusID) || occupied[v.BusID] {
			return fmt.Errorf("physical card %s has a whole-card reservation", v.BusID)
		}
		if err := checkVirtualOwnership(id, scope, v, states, physical); err != nil {
			return err
		}
		rows, err := query(v.BusID)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(rows, func(row vhcu.VDeviceInfo) bool { return row.Index == v.Index }) {
			return fmt.Errorf("vHCU %d is absent from its configured parent %s", v.Index, v.BusID)
		}
	}
	return nil
}

// A dynamic allocation grants access only to its scoped owner. An unmatched
// instance remains shareable only when no unresolved allocation can own it.
func checkVirtualOwnership(id string, scope []string, v image.VirtualDevice, states []*vhcu.State, physical []vhcu.PhysicalDevice) error {
	var owner *vhcu.State
	for _, st := range states {
		candidate := slices.Contains(st.Candidates, v.Index)
		if st.VdevIndex != v.Index && !candidate {
			if st.VdevIndex == vhcu.Unset {
				// Failed creates may leave VdevIndex unset, even when the driver
				// created an instance. Never classify it as an external vHCU just
				// because its index could not be committed to the state file.
				bus := allocationBusID(st, physical)
				if bus == "" || bus == v.BusID {
					return fmt.Errorf("cannot mount vHCU %d: unresolved dynamic allocation %s (%s) requires reconciliation", v.Index, st.ContainerID, st.Phase)
				}
			}
			continue
		}
		if owner != nil {
			return fmt.Errorf("vHCU %d has conflicting dynamic ownership records", v.Index)
		}
		if st.VdevIndex != v.Index || st.Phase != vhcu.PhaseActive {
			return fmt.Errorf("cannot mount vHCU %d: dynamic allocation %s is %s, not active", v.Index, st.ContainerID, st.Phase)
		}
		if st.PciBusID != v.BusID || st.Identity == "" || st.Identity != v.Identity {
			return fmt.Errorf("cannot mount vHCU %d: dynamic allocation identity changed or is unknown", v.Index)
		}
		if id == "" || st.ContainerID != id || len(scope) == 0 || !slices.Equal(st.RuntimeCommand, scope) {
			return fmt.Errorf("vHCU %d is dynamically owned by container %s; access requires the same container and OCI runtime scope", v.Index, st.ContainerID)
		}
		owner = st
	}
	return nil
}

func allocationBusID(st *vhcu.State, physical []vhcu.PhysicalDevice) string {
	if st.PciBusID != "" {
		return st.PciBusID
	}
	for _, p := range physical {
		if p.Index == st.DeviceIndex {
			return p.BusID
		}
	}
	return ""
}

func hasWholeRequest(selectors []string) bool {
	for _, s := range selectors {
		s = strings.ToLower(strings.TrimSpace(s))
		if s != "" && s != "void" && s != "none" {
			return true
		}
	}
	return false
}
