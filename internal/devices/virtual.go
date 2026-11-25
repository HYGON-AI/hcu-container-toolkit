/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package devices

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"syscall"
)

// ReadVirtualConfig binds parsed contents and the incarnation fingerprint to
// the same open file. Replacing a config with identical contents still creates
// a different instance, so content hashes alone cannot establish ownership.
func ReadVirtualConfig(path string) ([]byte, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		return nil, "", err
	}
	if !before.Mode().IsRegular() || before.Size() > 1<<20 {
		return nil, "", fmt.Errorf("invalid virtual configuration file %s", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil {
		return nil, "", err
	}
	after, err := f.Stat()
	if err != nil {
		return nil, "", err
	}
	current, err := os.Stat(path)
	if err != nil {
		return nil, "", err
	}
	if len(data) > 1<<20 || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || !os.SameFile(before, current) {
		return nil, "", fmt.Errorf("virtual configuration changed while reading %s", path)
	}
	stat, ok := before.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, "", fmt.Errorf("cannot identify configuration inode")
	}
	return data, fmt.Sprintf("%v:%v:%d:%x", stat.Dev, stat.Ino, before.ModTime().UnixNano(), sha256.Sum256(data)), nil
}
