/*
 * SPDX-License-Identifier: Apache-2.0
 * Copyright (c) 2026 Hygon Information Technology Co., Ltd.
 */

package devices

import "testing"

func TestResolveSelectorsUseSamePhysicalSet(t *testing.T) {
	cards := []Card{{BusID: "0000:81:00.0", TrackerIDs: []int{1}, UUIDs: []string{"0xabc", "abc"}}, {BusID: "0000:82:00.0", TrackerIDs: []int{0}}}
	for _, input := range [][]string{{"0", "1"}, {"0-1"}, {"all"}, {"0xABC", "0000:82:00.0"}, {"0", "0", "1"}} {
		got, err := Resolve(input, cards)
		if err != nil {
			t.Fatal(input, err)
		}
		if len(got) != 2 || got[0].TrackerIDs[0] != 1 || got[1].TrackerIDs[0] != 0 {
			t.Fatal(input, got)
		}
	}
	for _, input := range [][]string{{"0", "no-such-card"}, {"-1"}, {"0-99"}, {"2"}} {
		if _, err := Resolve(input, cards); err == nil {
			t.Fatal("invalid selector accepted", input)
		}
	}
	if !bdfPattern.MatchString("0000:81:00.0") || bdfPattern.MatchString("0000:81:00x0") {
		t.Fatal("incorrect BDF recognition")
	}
}
