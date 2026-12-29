/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package check

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/urfave/cli/v2"
	"hcu-container-toolkit/internal/config"
	"hcu-container-toolkit/internal/logger"
)

func TestCheckRejectsCDIBeforeDriverProbe(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := config.GetConfigFilePath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`[hcu-container-runtime]
mode = "cdi"
`), 0600); err != nil {
		t.Fatal(err)
	}
	err := performAction(cli.NewContext(cli.NewApp(), nil, nil), &logger.NullLogger{})
	if err == nil || !strings.Contains(err.Error(), "legacy") || !strings.Contains(err.Error(), "auto") || !strings.Contains(err.Error(), "cdi") {
		t.Fatalf("expected CDI rejection listing legacy and auto as allowed modes, got %v", err)
	}
}
