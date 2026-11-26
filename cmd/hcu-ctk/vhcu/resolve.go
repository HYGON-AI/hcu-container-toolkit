/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package vhcu

import (
	"encoding/json"
	"fmt"

	"hcu-container-toolkit/cmd/hcu-ctk/vhcu/common"
	"hcu-container-toolkit/internal/logger"
	"hcu-container-toolkit/internal/vhcu"

	"github.com/urfave/cli/v2"
)

// NewResolveCommand adds administrator recovery without exposing the internal
// poststop release command or accepting an unverified vdev ownership override.
func NewResolveCommand(l logger.Interface) *cli.Command {
	return newResolveCommand(func(id string, opts vhcu.ResolveOptions) (*vhcu.Resolution, error) {
		manager, err := common.NewManager(l)
		if err != nil {
			return nil, err
		}
		return manager.Resolve(id, opts, vhcu.ProbeRuntime)
	})
}

func newResolveCommand(resolve func(string, vhcu.ResolveOptions) (*vhcu.Resolution, error)) *cli.Command {
	return &cli.Command{
		Name:  "resolve",
		Usage: "Preview or confirm recovery of a preserved vHCU ownership record",
		UsageText: `hcu-ctk vhcu resolve [--forget | --vdev N] [--confirm TOKEN] <container_id>

Examples:
    hcu-ctk vhcu resolve --forget <container_id>
    hcu-ctk vhcu resolve --forget --confirm <preview_token> <container_id>
    hcu-ctk vhcu resolve --vdev 7 <container_id>

--forget removes only the ownership record after proving instance absence.
--vdev verifies original ownership and marks the record for release by vhcu gc.
Neither action changes driver resources or configuration files. The container
must be absent from its recorded OCI runtime, and related leases must be cleared.
Without --confirm, only a preview is returned.`,
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "forget", Usage: "Forget a record whose possible instances are confirmed absent"},
			&cli.IntFlag{Name: "vdev", Value: -1, Usage: "Verify the original instance and resume its release"},
			&cli.StringFlag{Name: "confirm", Usage: "Apply using the confirmation token from a prior preview"},
		},
		Before: func(c *cli.Context) error { return common.ValidateRoot() },
		Action: func(c *cli.Context) error {
			if c.Args().Len() != 1 || c.Bool("forget") == c.IsSet("vdev") || (c.IsSet("vdev") && c.Int("vdev") < 0) || (c.IsSet("confirm") && c.String("confirm") == "") {
				return fmt.Errorf("usage: hcu-ctk vhcu resolve (--forget | --vdev N) [--confirm TOKEN] <container_id>; put flags before the container ID")
			}
			opts := vhcu.ResolveOptions{Forget: c.Bool("forget"), Confirm: c.String("confirm")}
			if c.IsSet("vdev") {
				idx := c.Int("vdev")
				opts.VdevIndex = &idx
			}
			result, err := resolve(c.Args().First(), opts)
			if err != nil {
				return err
			}
			encoder := json.NewEncoder(c.App.Writer)
			encoder.SetIndent("", "  ")
			return encoder.Encode(result)
		},
	}
}
