/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package edits

import (
	"bytes"
	"strings"
	"testing"

	"hcu-container-toolkit/internal/discover"

	ociSpecs "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/sirupsen/logrus"
)

func TestModifyLogsOnlyHooksBeingInjected(t *testing.T) {
	var output bytes.Buffer
	log := logrus.New()
	log.SetOutput(&output)
	track := discover.CreateTrackHook("/usr/bin/hcu-ctk", "owner", "token")
	link := discover.CreateSymlinkHook("/usr/bin/hcu-cdi-hook", []string{"target::link"})
	modifier, err := NewSpecEdits(log, discover.Merge(&track, &link))
	if err != nil {
		t.Fatal(err)
	}

	check := func(spec *ociSpecs.Spec, wantTrack, wantLink int) {
		t.Helper()
		output.Reset()
		if err := modifier.Modify(spec); err != nil {
			t.Fatal(err)
		}
		if h := spec.Hooks; h == nil || len(h.Poststop) != 1 || len(h.CreateContainer) != 1 {
			t.Fatalf("expected one hook per lifecycle, got %+v", h)
		}
		for path, want := range map[string]int{track.Path: wantTrack, link.Path: wantLink} {
			if got := strings.Count(output.String(), "Injecting "+path+" "); got != want {
				t.Errorf("expected %d injection logs for %s, got %d:\n%s", want, path, got, output.String())
			}
		}
	}

	spec := &ociSpecs.Spec{Hooks: &ociSpecs.Hooks{
		Poststop: []ociSpecs.Hook{{Path: track.Path, Args: track.Args}},
	}}
	check(spec, 0, 1)             // Only the createContainer hook is missing.
	check(spec, 0, 0)             // Retry the same bundle.
	check(&ociSpecs.Spec{}, 1, 1) // Reuse the modifier on a fresh bundle.
}
