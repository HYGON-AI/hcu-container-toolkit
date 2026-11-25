/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package main

import (
	"hcu-container-toolkit/internal/runtime"
	"os"
)

func main() {
	if err := runtime.New().Run(os.Args); err != nil {
		os.Exit(1)
	}
}
