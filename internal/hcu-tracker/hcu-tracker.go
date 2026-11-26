/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package hcuTracker

import (
	"encoding/json"
	"fmt"
	"hcu-container-toolkit/internal/devices"
	"hcu-container-toolkit/internal/hyhcu"
	"io"
	"os"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

type accessibility int

const (
	SHARED_ACCESS accessibility = iota
	EXCLUSIVE_ACCESS
)

// Interface for HCU Tracker package

type Interface interface {
	// Initialize HCU Tracker
	Init() error
	// Enable HCU Tracker
	Enable() error
	// Disable HCU Tracker
	Disable() error
	// Reset HCU Tracker
	Reset() error
	// Show HCUs  status
	ShowStatus() error

	// Make specified HCUs exclusive such that they can be used
	// by at most one container at any instance
	MakeHCUsExclusive(hcus string) error

	// Make specified HCUs shared such that they can be used
	// by any number of containers at any instance
	MakeHCUsShared(hcus string) error

	// Reserve HCUs for a container
	ReserveHCUs(hcus string, containerId string) ([]int, error)
	ReserveHCUsWithToken(hcus, containerID, token string) ([]int, error)
	ReleaseReservation(containerID, token string) error

	// Release all HCUs linked to a container
	ReleaseHCUs(containerId string) error
}

type hcu_status_t struct {
	// UUID of HCU
	UUID string `json:"uuid"`

	// Partition Type of the HCU
	PartitionType string `json:"partitionType"`

	// HCU accessibility
	Accessibility accessibility `json:"accessibility"`

	// Container Ids of the containers to which the HCU is assigned
	ContainerIds    []string          `json:"containerIds"`
	ContainerLeases map[string]string `json:"containerLeases,omitempty"`
	Reservations    map[string]string `json:"reservations,omitempty"`
}

type hcu_tracker_data_t struct {
	//Status of HCU Tracker
	Enabled bool   `json:"enabled"`
	BootID  string `json:"bootID,omitempty"`

	// Persistent policies and physical identities survive index/topology changes.
	Buses    map[int]string           `json:"busIDs,omitempty"`
	Policies map[string]accessibility `json:"policies,omitempty"`
	Detached map[string]hcu_status_t  `json:"detached,omitempty"`
	//Status of all HCUs
	HCUsStatus map[int]hcu_status_t `json:"hcusStatus"`

	// Info of all HCUs
	HCUsInfo map[int]hyhcu.DeviceInfo `json:"hcusInfo"`
}

// isHCUTrackerInitializedType is the type for functions
// that return if HCU Tracker is initialized
type isHCUTrackerInitializedType func() (bool, error)

// initializeHCUTrackerType is the type for functions that
// initialize HCU Tracker
type initializeHCUTrackerType func() error

// parseHCUsListType is the type for functions that parse
// HCU list strings and returns the valid and invalid HCU Ids
type parseHCUsListType func(string) ([]int, []string, []string, error)

// readHCUTrackerFileType is the type for functions that
// read the HCU Tracker file and return the HCUs status
type readHCUTrackerFileType func() (hcu_tracker_data_t, error)

// writeHCUTrackerFileType is the type for functions that
// write the HCUs status to HCU Tracker file
type writeHCUTrackerFileType func(hcu_tracker_data_t) error

// validateHCUsInfoType is the type for functions that
// validate the HCUs info
type validateHCUsInfoType func(map[int]hyhcu.DeviceInfo) (bool, error)

type hcu_tracker_t struct {
	// path to HCU Tracker lock file
	hcuTrackerLockFile string

	// function to check if HCU Tracker is initialized
	isHCUTrackerInitialized isHCUTrackerInitializedType

	// function to initialize HCU Tracker
	initializeHCUTracker initializeHCUTrackerType

	// function to parse HCU list strings
	parseHCUsList parseHCUsListType

	// function to read HCU Tracker file
	readHCUTrackerFile     readHCUTrackerFileType
	readHCUTrackerSnapshot readHCUTrackerFileType

	// function to write HCU Tracker file
	writeHCUTrackerFile writeHCUTrackerFileType

	// function to validate HCUs info
	validateHCUsInfo validateHCUsInfoType
}

const (
	hcuTrackerFile     = "/var/log/hcu-tracker.json"
	hcuTrackerLockFile = "/var/log/hcu-tracker.lock"
)

func acquireLock(lockFile string) (*flock.Flock, error) {
	lock := flock.New(lockFile)

	timeout := time.After(10 * time.Second)
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-timeout:
			return nil, fmt.Errorf("Acquiring lock timeout exceeded")
		case <-ticker.C:
			locker, err := lock.TryLock()
			if err != nil {
				return nil, fmt.Errorf("Failed to acquire lock, Error: %v", err)
			}
			if locker {
				return lock, nil
			}
		}
	}
}

func parseHCUsList(hcus string) ([]int, []string, []string, error) {
	// isHexString checks if a string contains only hexadecimal characters
	isHexString := func(s string) bool {
		if len(s) == 0 {
			return false
		}
		for _, c := range s {
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				return false
			}
		}
		return true
	}

	validHCUs := []int{}
	invalidHCUs := []string{}
	invalidHCUsRange := []string{}

	hcusInfo, err := hyhcu.GetHYHCUs()
	if err != nil {
		return []int{}, []string{}, []string{}, fmt.Errorf("Failed to get HCU info, Error: %v", err)
	}

	if hcus == "all" || hcus == "All" || hcus == "ALL" {
		for i := 0; i < len(hcusInfo); i++ {
			validHCUs = append(validHCUs, i)
		}
		return validHCUs, []string{}, []string{}, nil
	}

	uuidToHCUIdMap, err := hyhcu.GetUniqueIdToDeviceIndexMap()

	if err != nil {
		fmt.Printf("Failed to get UUID to HCU Id mappings: %v", err)
		uuidToHCUIdMap = make(map[string][]int)
	}

	for _, c := range strings.Split(hcus, ",") {
		if strings.HasPrefix(c, "0x") || strings.HasPrefix(c, "0X") ||
			(len(c) > 8 && isHexString(c)) {
			uuid := strings.ToLower(c)
			if !strings.HasPrefix(uuid, "0x") {
				uuid = "0x" + uuid
			}
			if hcuIds, exists := uuidToHCUIdMap[uuid]; exists {
				validHCUs = append(validHCUs, hcuIds...)
			} else {
				uuid = strings.TrimPrefix(uuid, "0x")
				if hcuIds, exists := uuidToHCUIdMap[uuid]; exists {
					validHCUs = append(validHCUs, hcuIds...)
				} else {
					invalidHCUs = append(invalidHCUs, c)
				}
			}
		} else if strings.Contains(c, "-") {
			devsRange := strings.SplitN(c, "-", 2)
			start, err0 := strconv.Atoi(devsRange[0])
			end, err1 := strconv.Atoi(devsRange[1])
			if err0 != nil || err1 != nil ||
				start < 0 || end < 0 || start > end {
				invalidHCUsRange = append(invalidHCUsRange, c)
			} else {
				for i := start; i <= end; i++ {
					if i < len(hcusInfo) {
						validHCUs = append(validHCUs, i)
					} else {
						invalidHCUs = append(invalidHCUs, strconv.Itoa(i))
					}
				}
			}
		} else {
			i, err := strconv.Atoi(c)
			if err == nil {
				if i >= 0 && i < len(hcusInfo) {
					validHCUs = append(validHCUs, i)
				} else {
					invalidHCUs = append(invalidHCUs, c)
				}
			} else {
				invalidHCUs = append(invalidHCUs, c)
			}
		}
	}

	sort.Ints(validHCUs)

	return validHCUs, invalidHCUs, invalidHCUsRange, nil
}

func isHCUTrackerInitialized() (bool, error) {
	hcuTrackerInitialized := false
	_, err := os.Stat(hcuTrackerFile)
	if err == nil {
		hcuTrackerInitialized = true
	} else {
		if !os.IsNotExist(err) {
			return false, fmt.Errorf("Error checking file %v, Error:%v", hcuTrackerFile, err)
		}
	}
	return hcuTrackerInitialized, nil
}

func readHCUTrackerFile() (hcu_tracker_data_t, error) {
	data, err := readTrackerSnapshot()
	if err != nil {
		return data, err
	}
	return reconcileCurrentTopology(data)
}
func readTrackerSnapshot() (hcu_tracker_data_t, error) {
	file, err := os.Open(hcuTrackerFile)
	if err != nil {
		return hcu_tracker_data_t{HCUsStatus: make(map[int]hcu_status_t), HCUsInfo: make(map[int]hyhcu.DeviceInfo)},
			fmt.Errorf("Error opening file, Error: %v", err)
	}
	defer file.Close()

	hcuTrackerData, err := decodeTrackerData(file)
	if err != nil {
		return hcu_tracker_data_t{}, err
	}
	current := trackerBootID()
	if hcuTrackerData.BootID != "" && current != "" && hcuTrackerData.BootID != current {
		for idx, status := range hcuTrackerData.HCUsStatus {
			status.ContainerIds = nil
			status.ContainerLeases = nil
			status.Reservations = nil
			hcuTrackerData.HCUsStatus[idx] = status
		}
		hcuTrackerData.Detached = nil
		hcuTrackerData.BootID = current
	}
	return hcuTrackerData, nil
}

func decodeTrackerData(r io.Reader) (hcu_tracker_data_t, error) {
	var data hcu_tracker_data_t
	d := json.NewDecoder(r)
	if err := d.Decode(&data); err != nil {
		return data, fmt.Errorf("invalid tracker state: %w", err)
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return data, fmt.Errorf("invalid trailing tracker state")
	}
	if data.HCUsStatus == nil || data.HCUsInfo == nil || len(data.HCUsStatus) != len(data.HCUsInfo) {
		return data, fmt.Errorf("incomplete tracker topology")
	}
	for id, status := range data.HCUsStatus {
		if _, ok := data.HCUsInfo[id]; !ok || id < 0 {
			return data, fmt.Errorf("missing tracker identity for HCU %d", id)
		}
		if status.Accessibility != SHARED_ACCESS && status.Accessibility != EXCLUSIVE_ACCESS {
			return data, fmt.Errorf("invalid accessibility on HCU %d", id)
		}
		if slices.Contains(status.ContainerIds, "") {
			return data, fmt.Errorf("empty reservation owner on HCU %d", id)
		}
		for token, owner := range status.Reservations {
			if token == "" || owner == "" || !slices.Contains(status.ContainerIds, owner) {
				return data, fmt.Errorf("inconsistent scoped reservation on HCU %d", id)
			}
		}
		for owner, token := range status.ContainerLeases {
			if token == "" || !slices.Contains(status.ContainerIds, owner) {
				return data, fmt.Errorf("inconsistent reservation token on HCU %d", id)
			}
		}
	}
	for bus, policy := range data.Policies {
		if bus == "" || (policy != SHARED_ACCESS && policy != EXCLUSIVE_ACCESS) {
			return data, fmt.Errorf("invalid physical access policy")
		}
	}
	for idx, bus := range data.Buses {
		if _, ok := data.HCUsStatus[idx]; !ok || bus == "" {
			return data, fmt.Errorf("invalid stable tracker identity")
		}
	}
	for bus, status := range data.Detached {
		if bus == "" || reservationCount(status) == 0 || slices.Contains(status.ContainerIds, "") {
			return data, fmt.Errorf("invalid detached reservation")
		}
		for token, owner := range status.Reservations {
			if token == "" || owner == "" || !slices.Contains(status.ContainerIds, owner) {
				return data, fmt.Errorf("invalid detached reservation token")
			}
		}
	}

	if _, err := reservationOwners(data); err != nil {
		return data, err
	}
	if len(data.Buses) > 0 && len(data.Buses) != len(data.HCUsStatus) {
		return data, fmt.Errorf("incomplete stable tracker identities")
	}

	return data, nil
}

// reservationOwners validates and indexes every scoped reservation in the
// tracker file. A token is an allocation incarnation and must have one owner
// across all physical cards, including detached records and sibling DRM slots.
func reservationOwners(data hcu_tracker_data_t) (map[string]string, error) {
	owners := map[string]string{}
	check := func(status hcu_status_t, token, owner string) error {
		if token == "" || owner == "" || !slices.Contains(status.ContainerIds, owner) {
			return fmt.Errorf("invalid reservation owner")
		}
		if previous, ok := owners[token]; ok && previous != owner {
			return fmt.Errorf("conflicting reservation owner for token %s", token)
		}
		owners[token] = owner
		return nil
	}
	checkStatus := func(status hcu_status_t) error {
		for token, owner := range status.Reservations {
			if err := check(status, token, owner); err != nil {
				return err
			}
		}
		for owner, token := range status.ContainerLeases {
			if err := check(status, token, owner); err != nil {
				return err
			}
		}
		return nil
	}
	for _, status := range data.HCUsStatus {
		if err := checkStatus(status); err != nil {
			return nil, err
		}
	}
	for _, status := range data.Detached {
		if err := checkStatus(status); err != nil {
			return nil, err
		}
	}
	return owners, nil
}

func writeHCUTrackerFile(hcuTrackerData hcu_tracker_data_t) error {
	rememberPolicies(&hcuTrackerData)
	hcuTrackerData.BootID = trackerBootID()
	tempPath := hcuTrackerFile + ".tmp"
	tempFile, err := os.OpenFile(tempPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("Error creating temp file, Error: %v", err)
	}

	encoder := json.NewEncoder(tempFile)
	if err := encoder.Encode(hcuTrackerData); err != nil {
		tempFile.Close()
		os.Remove(tempPath)
		return fmt.Errorf("Error encoding JSON to temp file, Error: %v", err)
	}

	if err := tempFile.Sync(); err != nil {
		tempFile.Close()
		os.Remove(tempPath)
		return fmt.Errorf("Error syncing temp file: %v", err)
	}

	if err := tempFile.Close(); err != nil {
		_ = os.Remove(tempPath)
		return err
	}

	if err := os.Rename(tempPath, hcuTrackerFile); err != nil {
		return fmt.Errorf("Error renaming temp file: %v", err)
	}
	return nil
}

func initializeHCUTracker() error {
	var previous hcu_tracker_data_t
	if old, err := readTrackerSnapshot(); err == nil {
		previous = old
		for _, status := range old.Detached {
			if reservationCount(status) > 0 {
				return fmt.Errorf("cannot reset tracker with detached reservations")
			}
		}
		for _, status := range old.HCUsStatus {
			if len(status.ContainerIds) > 0 {
				return fmt.Errorf("cannot reset tracker with active reservations; release or reconcile them first")
			}
		}
	} else if _, statErr := os.Stat(hcuTrackerFile); !os.IsNotExist(statErr) {
		return err
	}
	hcusInfo, err := hyhcu.GetHYHCUs()
	if err != nil {
		return fmt.Errorf("Failed to get HY HCUs info, Error: %v", err)
	}

	uuidToHCUIdMap, err := hyhcu.GetUniqueIdToDeviceIndexMap()
	if err != nil {
		uuidToHCUIdMap = make(map[string][]int) // Continue with empty map
	}
	hcuIdToUUIDMap := make(map[int]string)
	for uuid, hcuIds := range uuidToHCUIdMap {
		if strings.HasPrefix(uuid, "0x") || strings.HasPrefix(uuid, "0X") {
			uuid = uuid[2:]
		}
		uuid = "0x" + strings.ToUpper(uuid)
		for _, hcuId := range hcuIds {
			hcuIdToUUIDMap[hcuId] = uuid
		}
	}

	hcuTrackerData := hcu_tracker_data_t{Enabled: false, HCUsStatus: make(map[int]hcu_status_t), HCUsInfo: make(map[int]hyhcu.DeviceInfo)}
	for hcuId, hcuInfo := range hcusInfo {
		hcuTrackerData.HCUsInfo[hcuId] = hcuInfo
		hcuTrackerData.HCUsStatus[hcuId] = hcu_status_t{
			UUID:          hcuIdToUUIDMap[hcuId],
			PartitionType: hcusInfo[hcuId].PartitionType,
			Accessibility: SHARED_ACCESS,
			ContainerIds:  []string{},
		}
	}

	if len(previous.HCUsInfo) > 0 && reflect.DeepEqual(previous.HCUsInfo, hcuTrackerData.HCUsInfo) {
		previous, err = reconcileCurrentTopology(previous)
		if err != nil {
			return err
		}
	}
	hcuTrackerData.Policies = previous.Policies
	hcuTrackerData.Buses = map[int]string{}
	for idx, info := range hcuTrackerData.HCUsInfo {
		bus, err := devices.BusForDRM(info.DrmDevices)
		if err != nil {
			return err
		}
		hcuTrackerData.Buses[idx] = bus
		status := hcuTrackerData.HCUsStatus[idx]
		status.Accessibility = hcuTrackerData.Policies[bus]
		hcuTrackerData.HCUsStatus[idx] = status
	}
	return writeHCUTrackerFile(hcuTrackerData)
}

func validateHCUsInfo(savedHCUsInfo map[int]hyhcu.DeviceInfo) (bool, error) {
	tempHCUsInfo, err := hyhcu.GetHYHCUs()
	if err != nil {
		return false, fmt.Errorf("Failed to get HY HCUs info, Error: %v", err)
	}
	currentHCUsInfo := make(map[int]hyhcu.DeviceInfo)
	for hcuId, hcuInfo := range tempHCUsInfo {
		currentHCUsInfo[hcuId] = hcuInfo
	}

	equal := reflect.DeepEqual(savedHCUsInfo, currentHCUsInfo)
	if equal != true {
		return false, fmt.Errorf("HCU topology changed; reconcile active containers before resetting tracker")
	}

	return true, nil
}

func (hcuTracker *hcu_tracker_t) Init() (err error) {
	lock, err := acquireLock(hcuTracker.hcuTrackerLockFile)
	if err != nil {
		return fmt.Errorf("Init lock failed: %v", err)
	}

	defer func() {
		if lock != nil {
			_ = lock.Unlock()
		}
	}()

	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("Panic in Init: %v", r)
		}
	}()

	err = hcuTracker.initializeHCUTracker()
	if err != nil {
		return fmt.Errorf("Failed to initialize HCU Tracker, Error: %v", err)
	}

	return nil
}

func (hcuTracker *hcu_tracker_t) Enable() (err error) {
	lock, err := acquireLock(hcuTracker.hcuTrackerLockFile)
	if err != nil {
		return fmt.Errorf("Enable lock failed: %v", err)
	}

	defer func() {
		if lock != nil {
			_ = lock.Unlock()
		}
	}()

	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("Panic in Enable: %v", r)
		}
	}()

	hcuTrackerInitialized, err := hcuTracker.isHCUTrackerInitialized()
	if err != nil {
		return fmt.Errorf("Failed to check if HCU Tracker is initialized, Error: %v\n", err)
	}

	if !hcuTrackerInitialized {
		err := hcuTracker.initializeHCUTracker()
		if err != nil {
			return err
		}
	}

	hcusTrackerData, err := hcuTracker.readHCUTrackerFile()
	if err != nil {
		fmt.Printf("Failed to show HCU Tracker status, Error: %v\n", err)
		return err
	}

	if hcusTrackerData.Enabled {
		fmt.Printf("HCU Tracker is already enabled\n")
		return nil
	}

	for idx, status := range hcusTrackerData.HCUsStatus {
		if status.Accessibility == EXCLUSIVE_ACCESS && reservationCount(status) > 1 {
			return fmt.Errorf("cannot enable exclusive policy on HCU %d with multiple reservations; change policy to shared first", idx)
		}
	}
	hcusTrackerData.Enabled = true

	err = hcuTracker.writeHCUTrackerFile(hcusTrackerData)
	if err != nil {
		fmt.Printf("Failed to enable HCU Tracker, Error: %v\n", err)
		return err
	}

	fmt.Printf("HCU Tracker has been enabled\n")
	return nil
}

func (hcuTracker *hcu_tracker_t) Disable() (err error) {
	lock, err := acquireLock(hcuTracker.hcuTrackerLockFile)
	if err != nil {
		return fmt.Errorf("Disable lock failed: %v", err)
	}

	defer func() {
		if lock != nil {
			_ = lock.Unlock()
		}
	}()

	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("Panic in Disable: %v", r)
		}
	}()

	hcuTrackerInitialized, err := hcuTracker.isHCUTrackerInitialized()
	if err != nil {
		fmt.Printf("Failed to check if HCU Tracker is initialized, Error:%v\n", err)
		return err
	}

	if !hcuTrackerInitialized {
		err := hcuTracker.initializeHCUTracker()
		if err != nil {
			fmt.Printf("Failed to disable HCU Tracker, Error: %v\n", err)
			return err
		}
	} else {
		hcusTrackerData, err := hcuTracker.readHCUTrackerFile()
		if err != nil {
			fmt.Printf("Failed to disable HCU Tracker, Error: %v\n", err)
			return err
		}

		hcusTrackerData.Enabled = false

		err = hcuTracker.writeHCUTrackerFile(hcusTrackerData)
		if err != nil {
			fmt.Printf("Failed to disable HCU Tracker, Error: %v\n", err)
			return err
		}
	}

	fmt.Printf("HCU Tracker has been disabled\n")
	return nil
}

func (hcuTracker *hcu_tracker_t) Reset() (err error) {
	lock, err := acquireLock(hcuTracker.hcuTrackerLockFile)
	if err != nil {
		return fmt.Errorf("Reset lock failed: %v", err)
	}

	defer func() {
		if lock != nil {
			_ = lock.Unlock()
		}
	}()

	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("Panic in Reset: %v", r)
		}
	}()

	hcuTrackerInitialized, err := hcuTracker.isHCUTrackerInitialized()
	if err != nil {
		fmt.Printf("Failed to check if HCU Tracker is initialized, Error:%v\n", err)
		return err
	}

	hcuTrackerEnabled := false

	if !hcuTrackerInitialized {
		err := hcuTracker.initializeHCUTracker()
		if err != nil {
			fmt.Printf("Failed to reset HCU Tracker, Error: %v\n", err)
			return err
		}
	} else {
		read := hcuTracker.readHCUTrackerFile
		if hcuTracker.readHCUTrackerSnapshot != nil {
			read = hcuTracker.readHCUTrackerSnapshot
		}
		hcusTrackerData, err := read()
		if err != nil {
			fmt.Printf("Failed to reset HCU Tracker, Error: %v\n", err)
			return err
		}

		hcuTrackerEnabled = hcusTrackerData.Enabled

		err = hcuTracker.initializeHCUTracker()
		if err != nil {
			fmt.Printf("Failed to reset HCU Tracker, Error: %v\n", err)
			return err
		}

		hcusTrackerData, err = hcuTracker.readHCUTrackerFile()
		if err != nil {
			fmt.Printf("Failed to reset HCU Tracker, Error: %v\n", err)
			return err
		}

		if hcuTrackerEnabled == true {
			hcusTrackerData.Enabled = true
			err = hcuTracker.writeHCUTrackerFile(hcusTrackerData)
			if err != nil {
				fmt.Printf("Failed to reset HCU Tracker, Error: %v\n", err)
				return err
			}
		}
	}

	fmt.Printf("HCU Tracker has been reset\n")
	if hcuTrackerEnabled {
		fmt.Printf("Since HCU Tracker was enabled, it is recommended to stop and restart running containers to get the most accurate HCU Tracker status\n")
	}
	return nil
}

func (hcuTracker *hcu_tracker_t) ShowStatus() (err error) {
	lock, err := acquireLock(hcuTracker.hcuTrackerLockFile)
	if err != nil {
		return fmt.Errorf("ShowStatus lock failed: %v", err)
	}

	defer func() {
		if lock != nil {
			_ = lock.Unlock()
		}
	}()

	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("Panic in ShowStatus: %v", r)
		}
	}()

	hcuTrackerInitialized, err := hcuTracker.isHCUTrackerInitialized()
	if err != nil {
		fmt.Printf("Failed to check if HCU Tracker is initialized, Error:%v\n", err)
		return err
	}

	if !hcuTrackerInitialized {
		err := hcuTracker.initializeHCUTracker()
		if err != nil {
			return err
		}
	}

	hcusTrackerData, err := hcuTracker.readHCUTrackerFile()
	if err != nil {
		fmt.Printf("Failed to show HCU Tracker status, Error: %v\n", err)
		return err
	}

	if hcusTrackerData.Enabled == false {
		fmt.Printf("HCU Tracker accessibility policy is disabled (whole-card reservations are still tracked)\n")
	}

	result, err := hcuTracker.validateHCUsInfo(hcusTrackerData.HCUsInfo)
	if err != nil || result != true {
		return err
	}

	fmt.Println(strings.Repeat("-", 120))
	fmt.Printf("%-10s%-25s%-20s%-65s\n", "HCU Id", "UUID", "Accessibility", "Container Ids")
	fmt.Println(strings.Repeat("-", 120))
	for hcuId := 0; hcuId < len(hcusTrackerData.HCUsStatus); hcuId++ {
		var accessibility string
		switch hcusTrackerData.HCUsStatus[hcuId].Accessibility {
		case SHARED_ACCESS:
			accessibility = "Shared"
		case EXCLUSIVE_ACCESS:
			accessibility = "Exclusive"
		default:
			fmt.Printf("Invalid accessibility value %v\n", hcusTrackerData.HCUsStatus[hcuId].Accessibility)
			break
		}

		if len(hcusTrackerData.HCUsStatus[hcuId].ContainerIds) > 0 {
			for idx, id := range hcusTrackerData.HCUsStatus[hcuId].ContainerIds {
				if idx == 0 {
					fmt.Printf("%-10v%-25s%-20v%-65v\n", hcuId, hcusTrackerData.HCUsStatus[hcuId].UUID, accessibility, id)
				} else {
					fmt.Printf("%-10v%-25v%-20v%-65v\n", "", "", "", id)
				}
			}
		} else {
			fmt.Printf("%-10v%-25v%-20v%-65v\n", hcuId, hcusTrackerData.HCUsStatus[hcuId].UUID, accessibility, "None")
		}
	}

	for bus, status := range hcusTrackerData.Detached {
		fmt.Printf("Detached card %s: %v (reservations retained)\n", bus, status.ContainerIds)
	}

	return nil
}

func (hcuTracker *hcu_tracker_t) MakeHCUsExclusive(hcus string) (err error) {
	lock, err := acquireLock(hcuTracker.hcuTrackerLockFile)
	if err != nil {
		return fmt.Errorf("MakeHCUsExclusive lock failed: %v", err)
	}

	defer func() {
		if lock != nil {
			_ = lock.Unlock()
		}
	}()

	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("Panic in MakeHCUsExclusive: %v", r)
		}
	}()

	hcuTrackerInitialized, err := hcuTracker.isHCUTrackerInitialized()
	if err != nil {
		fmt.Printf("Failed to check if HCU Tracker is initialized, Error:%v\n", err)
		return err
	}

	if !hcuTrackerInitialized {
		err := hcuTracker.initializeHCUTracker()
		if err != nil {
			return err
		}
	}

	hcusTrackerData, err := hcuTracker.readHCUTrackerFile()
	if err != nil {
		fmt.Printf("Failed to make HCUs exclusive, Error: %v\n", err)
		return err
	}

	result, err := hcuTracker.validateHCUsInfo(hcusTrackerData.HCUsInfo)
	if err != nil || result != true {
		return err
	}

	validHCUs, invalidHCUs, invalidHCUsRange, err := hcuTracker.resolveHCUsList(hcus, hcusTrackerData)
	if err != nil {
		fmt.Printf("Failed to parse HCUs list, Error: %v\n", err)
		return err
	}

	if len(invalidHCUs) > 0 || len(invalidHCUsRange) > 0 {
		return fmt.Errorf("invalid HCUs %v ranges %v", invalidHCUs, invalidHCUsRange)
	}
	validHCUs = expandPhysicalIDs(hcusTrackerData, validHCUs)
	for _, idx := range validHCUs {
		if reservationCount(hcusTrackerData.HCUsStatus[idx]) > 1 {
			return fmt.Errorf("cannot make HCU %d exclusive: multiple containers are using it", idx)
		}
	}
	for _, idx := range validHCUs {
		status := hcusTrackerData.HCUsStatus[idx]
		status.Accessibility = EXCLUSIVE_ACCESS
		hcusTrackerData.HCUsStatus[idx] = status
	}

	err = hcuTracker.writeHCUTrackerFile(hcusTrackerData)
	if err != nil {
		fmt.Printf("Failed to make HCUs exclusive, Error: %v\n", err)
		return err
	}

	if len(validHCUs) > 0 {
		fmt.Printf("HCUs %v have been made exclusive\n", validHCUs)
	}

	return nil
}

func (hcuTracker *hcu_tracker_t) MakeHCUsShared(hcus string) (err error) {
	lock, err := acquireLock(hcuTracker.hcuTrackerLockFile)
	if err != nil {
		return fmt.Errorf("MakeHCUsShared lock failed: %v", err)
	}

	defer func() {
		if lock != nil {
			_ = lock.Unlock()
		}
	}()

	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("Panic in MakeHCUsShared: %v", r)
		}
	}()

	hcuTrackerInitialized, err := hcuTracker.isHCUTrackerInitialized()

	if err != nil {
		fmt.Printf("Failed to check if HCU Tracker is initialized, Error:%v\n", err)
		return err
	}

	if !hcuTrackerInitialized {
		err = hcuTracker.initializeHCUTracker()
		if err != nil {
			return err
		}
	}

	hcusTrackerData, err := hcuTracker.readHCUTrackerFile()
	if err != nil {
		fmt.Printf("Failed to make HCUs %v shared, Error: %v\n", hcus, err)
		return err
	}

	result, err := hcuTracker.validateHCUsInfo(hcusTrackerData.HCUsInfo)
	if err != nil || result != true {
		return err
	}

	validHCUs, invalidHCUs, invalidHCUsRange, err := hcuTracker.resolveHCUsList(hcus, hcusTrackerData)
	if err != nil {
		fmt.Printf("Failed to parse HCUs list %v, Error: %v\n", hcus, err)
		return err
	}

	if len(invalidHCUs) > 0 || len(invalidHCUsRange) > 0 {
		return fmt.Errorf("invalid HCUs %v ranges %v", invalidHCUs, invalidHCUsRange)
	}
	validHCUs = expandPhysicalIDs(hcusTrackerData, validHCUs)
	for _, idx := range validHCUs {
		status := hcusTrackerData.HCUsStatus[idx]
		status.Accessibility = SHARED_ACCESS
		hcusTrackerData.HCUsStatus[idx] = status
	}

	err = hcuTracker.writeHCUTrackerFile(hcusTrackerData)
	if err != nil {
		fmt.Printf("Failed to make HCUs shared, Error: %v\n", err)
		return err
	}

	if len(validHCUs) > 0 {
		fmt.Printf("HCUs %v have been made shared\n", validHCUs)
	}

	return nil
}

// ReserveHCUs is retained for callers without a scoped lease token.
func (t *hcu_tracker_t) ReserveHCUs(hcus, id string) ([]int, error) { return t.reserve(hcus, id, "") }
func (t *hcu_tracker_t) ReserveHCUsWithToken(hcus, id, token string) ([]int, error) {
	if token == "" {
		return nil, fmt.Errorf("reservation token is required")
	}
	return t.reserve(hcus, id, token)
}
func (t *hcu_tracker_t) reserve(hcus, id, token string) ([]int, error) {
	lock, err := acquireLock(t.hcuTrackerLockFile)
	if err != nil {
		return nil, err
	}
	defer lock.Unlock()
	initialized, err := t.isHCUTrackerInitialized()
	if err != nil {
		return nil, err
	}
	if !initialized {
		if err := t.initializeHCUTracker(); err != nil {
			return nil, err
		}
	}
	data, err := t.readHCUTrackerFile()
	if err != nil {
		return nil, err
	}
	ids, invalid, ranges, err := t.resolveHCUsList(hcus, data)
	if err != nil {
		return nil, err
	}
	if len(invalid) > 0 || len(ranges) > 0 {
		return nil, fmt.Errorf("invalid HCUs %v ranges %v", invalid, ranges)
	}
	ids = expandPhysicalIDs(data, ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if !data.Enabled && token == "" {
		return ids, nil
	}
	valid, err := t.validateHCUsInfo(data.HCUsInfo)
	if err != nil {
		return nil, err
	}
	if !valid {
		return nil, fmt.Errorf("HCU topology changed")
	}
	owners, err := reservationOwners(data)
	if err != nil {
		return nil, err
	}
	if token != "" {
		if owner, exists := owners[token]; exists && owner != id {
			return nil, fmt.Errorf("reservation token belongs to another container")
		}
	}
	// Validate every target before modifying any card.
	for _, idx := range ids {
		status, ok := data.HCUsStatus[idx]
		if !ok {
			return nil, fmt.Errorf("unknown tracker HCU %d", idx)
		}
		status = normalizedStatus(status)
		owns := token != "" && status.Reservations[token] == id
		legacy := legacyOwners(status)
		if token == "" {
			owns = slices.Contains(legacy, id)
		}
		if token != "" && slices.Contains(legacy, id) {
			return nil, fmt.Errorf("container %s has an unscoped legacy reservation on HCU %d", id, idx)
		}
		if owner, exists := status.Reservations[token]; exists && owner != id {
			return nil, fmt.Errorf("reservation token belongs to another container")
		}
		if data.Enabled && status.Accessibility == EXCLUSIVE_ACCESS && reservationCount(status) > 0 && !owns {
			return nil, fmt.Errorf("HCU %d is exclusive and already in use", idx)
		}
	}
	for _, idx := range ids {
		status := normalizedStatus(data.HCUsStatus[idx])
		if !slices.Contains(status.ContainerIds, id) {
			status.ContainerIds = append(status.ContainerIds, id)
		}
		if token != "" {
			status.Reservations[token] = id
		}
		data.HCUsStatus[idx] = status
	}
	if err := t.writeHCUTrackerFile(data); err != nil {
		return nil, err
	}
	return ids, nil
}

// ReleaseReservation ignores stale hook tokens. Legacy hooks only remove legacy
// entries; they cannot release newly tokenized reservations.
func (t *hcu_tracker_t) ReleaseReservation(id, token string) error {
	if token == "" {
		return fmt.Errorf("reservation token is required")
	}
	return t.release(id, token)
}
func (t *hcu_tracker_t) ReleaseHCUs(id string) error { return t.release(id, "") }
func (t *hcu_tracker_t) release(id, token string) error {
	lock, err := acquireLock(t.hcuTrackerLockFile)
	if err != nil {
		return err
	}
	defer lock.Unlock()
	initialized, err := t.isHCUTrackerInitialized()
	if err != nil || !initialized {
		return err
	}
	read := t.readHCUTrackerFile
	if t.readHCUTrackerSnapshot != nil {
		read = t.readHCUTrackerSnapshot
	}
	data, err := read()
	if err != nil {
		return err
	}
	for idx, status := range data.HCUsStatus {
		data.HCUsStatus[idx] = releaseStatus(status, id, token)
	}
	for bus, status := range data.Detached {
		status = releaseStatus(status, id, token)
		if reservationCount(status) == 0 {
			delete(data.Detached, bus)
		} else {
			data.Detached[bus] = status
		}
	}

	return t.writeHCUTrackerFile(data)
}

func New() (Interface, error) {
	hcuTracker := &hcu_tracker_t{
		hcuTrackerLockFile:      hcuTrackerLockFile,
		isHCUTrackerInitialized: isHCUTrackerInitialized,
		initializeHCUTracker:    initializeHCUTracker,
		parseHCUsList:           parseHCUsList,
		readHCUTrackerFile:      readHCUTrackerFile,
		readHCUTrackerSnapshot:  readTrackerSnapshot,
		writeHCUTrackerFile:     writeHCUTrackerFile,
		validateHCUsInfo:        validateHCUsInfo,
	}
	return hcuTracker, nil
}

func trackerBootID() string {
	data, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// Tokens identify reservation incarnations; container IDs are only display
// metadata. Two OCI roots may contain the same container ID concurrently.
func normalizedStatus(status hcu_status_t) hcu_status_t {
	owners := make(map[string]string, len(status.Reservations)+len(status.ContainerLeases))
	for token, id := range status.Reservations {
		owners[token] = id
	}
	for id, token := range status.ContainerLeases {
		owners[token] = id
	}
	status.Reservations = owners
	status.ContainerLeases = nil
	return status
}
func legacyOwners(status hcu_status_t) []string {
	var result []string
	for _, id := range status.ContainerIds {
		tokenized := false
		for _, owner := range status.Reservations {
			if owner == id {
				tokenized = true
				break
			}
		}
		if !tokenized && !slices.Contains(result, id) {
			result = append(result, id)
		}
	}
	return result
}
func reservationCount(status hcu_status_t) int {
	status = normalizedStatus(status)
	return len(status.Reservations) + len(legacyOwners(status))
}

func releaseStatus(status hcu_status_t, id, token string) hcu_status_t {
	status = normalizedStatus(status)
	legacy := legacyOwners(status)
	if token == "" {
		legacy = slices.DeleteFunc(legacy, func(v string) bool { return v == id })
	} else if status.Reservations[token] == id {
		delete(status.Reservations, token)
	}
	status.ContainerIds = legacy
	tokens := make([]string, 0, len(status.Reservations))
	for tok := range status.Reservations {
		tokens = append(tokens, tok)
	}
	slices.Sort(tokens)
	for _, tok := range tokens {
		if owner := status.Reservations[tok]; !slices.Contains(status.ContainerIds, owner) {
			status.ContainerIds = append(status.ContainerIds, owner)
		}
	}
	return status
}
