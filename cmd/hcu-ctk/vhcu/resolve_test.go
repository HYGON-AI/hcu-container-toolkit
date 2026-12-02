/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package vhcu

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/urfave/cli/v2"
	"hcu-container-toolkit/internal/vhcu"
)

func TestResolveCommandArgumentsAndPreview(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		args                 []string
		valid, apply, forget bool
	}{
		{name: "forget preview", args: []string{"--forget", "owner"}, valid: true, forget: true},
		{name: "confirm", args: []string{"--forget", "--confirm", "token", "owner"}, valid: true, apply: true, forget: true},
		{name: "zero index", args: []string{"--vdev", "0", "owner"}, valid: true},
		{name: "missing action", args: []string{"owner"}},
		{name: "both actions", args: []string{"--forget", "--vdev", "0", "owner"}},
		{name: "negative index", args: []string{"--vdev", "-1", "owner"}},
		{name: "missing ID", args: []string{"--forget"}},
		{name: "empty confirm", args: []string{"--forget", "--confirm=", "owner"}},
		{name: "flags after ID", args: []string{"owner", "--forget"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			command := newResolveCommand(func(id string, opts vhcu.ResolveOptions) (*vhcu.Resolution, error) {
				called = true
				if id != "owner" || opts.Forget != tc.forget || (opts.Confirm != "") != tc.apply || (!tc.forget && (opts.VdevIndex == nil || *opts.VdevIndex != 0)) {
					t.Fatalf("wrong recovery request: %s %+v", id, opts)
				}
				return &vhcu.Resolution{ContainerID: id, Applied: tc.apply, Confirmation: "token"}, nil
			})
			command.Before = nil // Root checking is independent of argument parsing.
			var out bytes.Buffer
			app := &cli.App{Commands: []*cli.Command{command}, Writer: &out, ErrWriter: &out}
			err := app.Run(append([]string{"hcu-ctk", "resolve"}, tc.args...))
			if (err == nil) != tc.valid || called != tc.valid {
				t.Fatalf("unexpected parse verdict: called=%v err=%v", called, err)
			}
			if tc.valid {
				var result vhcu.Resolution
				if err := json.Unmarshal(out.Bytes(), &result); err != nil || result.Applied != tc.apply {
					t.Fatalf("invalid preview/apply output: %s %v", out.String(), err)
				}
			}
		})
	}
}
