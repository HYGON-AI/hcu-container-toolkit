/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package status

import (
	"fmt"
	"hcu-container-toolkit/internal/admission"
	"hcu-container-toolkit/internal/config"
	hcuTracker "hcu-container-toolkit/internal/hcu-tracker"
	"hcu-container-toolkit/internal/vhcu"
	"os/user"

	"hcu-container-toolkit/internal/logger"

	"github.com/urfave/cli/v2"
)

type command struct {
	logger logger.Interface
}

func NewCommand(logger logger.Interface) *cli.Command {
	c := command{
		logger: logger,
	}
	return c.build()
}
func (c *command) build() *cli.Command {
	hcuTrackerStatusCmd := cli.Command{
		Name:      "status",
		Usage:     "Show Status of HCUs",
		UsageText: "hcu-ctk hcu-tracker status [options]",
		Before: func(c *cli.Context) error {
			return validateGenOptions(c)
		},
		Action: func(c *cli.Context) error {
			return performAction(c)
		},
	}

	return &hcuTrackerStatusCmd
}

func validateGenOptions(c *cli.Context) error {
	curUser, err := user.Current()
	if err != nil || curUser.Uid != "0" {
		return fmt.Errorf("Permission denied: Not running as root")
	}

	return nil
}

func performAction(c *cli.Context) error {
	hcuTracker, err := hcuTracker.New()
	if err != nil {
		return fmt.Errorf("Failed to create HCU tracker, Error: %v", err)
	}

	err = hcuTracker.ShowStatus()
	if err != nil {
		return fmt.Errorf("Failed to show HCUs status, Error: %v", err)
	}

	leases, err := admission.Default().Leases()
	if err != nil {
		return err
	}
	fmt.Fprintf(c.App.Writer, "Whole-card admission leases: %d\n", len(leases))
	for _, l := range leases {
		fmt.Fprintf(c.App.Writer, "  container=%s cards=%v lease=%s\n", l.ContainerID, l.BusIDs, l.Token)
	}
	cfg, err := config.GetConfig()
	if err != nil {
		return err
	}
	backend, cards, err := vhcu.InspectionBackend(cfg.HCUContainerRuntimeConfig.VHCU.HysmiPath)
	if err != nil {
		return fmt.Errorf("virtual inventory is unknown: %w", err)
	}
	if backend == nil {
		fmt.Fprintln(c.App.Writer, "Virtual-device inventory unsupported on this driver")
		return nil
	}
	for _, card := range cards {
		rows, err := backend.ListVDevices(card.Index)
		if err != nil {
			return err
		}
		reason := "no driver vHCUs; other admission checks apply"
		if len(rows) > 0 {
			reason = "denied: vHCU instances exist"
		}
		fmt.Fprintf(c.App.Writer, "  physical=%d pci=%s vHCUs=%d new-whole-card=%s\n", card.Index, card.BusID, len(rows), reason)
	}

	return nil
}
