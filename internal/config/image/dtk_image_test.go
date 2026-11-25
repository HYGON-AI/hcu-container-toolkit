/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package image

import (
	"reflect"
	"testing"
)

func TestWholeRequestSources(t *testing.T) {
	for _, tc := range []struct {
		env  []string
		want []string
	}{
		{[]string{"HCU_VISIBLE_DEVICES=0", "NVIDIA_VISIBLE_DEVICES=1"}, []string{"0", "1"}},
		{[]string{"ROCM_VERSION=6.3"}, []string{"all"}},
		{[]string{"ROCM_VERSION=6.3", "VHCU_VISIBLE_DEVICES=0"}, nil},
		{[]string{"ROCM_VERSION=6.3", "HCU_VHCU_MEM=1024"}, nil},
		{[]string{"DOCKER_RESOURCE_HCU=0xabc,0xdef"}, []string{"0xabc", "0xdef"}},
	} {
		img, err := New(WithEnv(tc.env))
		if err != nil {
			t.Fatal(err)
		}
		got := img.DevicesFromEnvvars(EnvVarHCUVisibleDevices, EnvVarNvidiaVisibleDevices).List()
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatal(tc.env, got, tc.want)
		}
	}
}
func TestCanonicalViewDoesNotReintroduceResources(t *testing.T) {
	img, err := New(WithEnv([]string{"ROCM_VERSION=6.3", "HCU_VISIBLE_DEVICES=0", "NVIDIA_VISIBLE_DEVICES=1", "DOCKER_RESOURCE_HCU=bad"}))
	if err != nil {
		t.Fatal(err)
	}
	normalized := img.WithWholeDevices([]string{"0000:81:00.0"}, "token")
	got := normalized.DevicesFromEnvvars(EnvVarHCUVisibleDevices, EnvVarNvidiaVisibleDevices).List()
	if !reflect.DeepEqual(got, []string{"0000:81:00.0"}) {
		t.Fatal(got)
	}
	if img.Getenv(EnvVarNvidiaVisibleDevices) != "1" {
		t.Fatal("mutated source image")
	}
}
