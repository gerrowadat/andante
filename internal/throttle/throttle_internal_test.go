// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 Dave O'Connor

package throttle

import (
	"strconv"
	"testing"
	"time"
)

func TestTheWaitDoublesAndStops(t *testing.T) {
	th := New()
	now := time.Now()
	var last time.Duration
	for range freeForPair {
		th.Failed("a", "dave", now)
	}
	if got := th.Wait("a", "dave", now); got != 0 {
		t.Fatalf("wait during the free tries = %s", got)
	}
	for range 30 {
		th.Failed("a", "dave", now)
		got := th.Wait("a", "dave", now)
		if got < last || got > longestWait {
			t.Errorf("wait went from %s to %s", last, got)
		}
		last = got
	}
	if last != longestWait {
		t.Errorf("the wait stopped at %s", last)
	}
}

func TestSuccessClearsThePairAndNotTheAddress(t *testing.T) {
	th := New()
	now := time.Now()
	for range freeForAddress + 1 {
		th.Failed("a", "dave", now)
	}
	th.Succeeded("a", "dave")
	if got := th.Wait("a", "someone-else", now); got == 0 {
		t.Error("logging in cleared the address's strikes")
	}
}

func TestSweepingForgetsWhatsStale(t *testing.T) {
	th := New()
	now := time.Now()
	for i := range sweepAt {
		th.Failed("a"+strconv.Itoa(i), "dave", now)
	}
	later := now.Add(entryLife + time.Hour)
	th.Failed("fresh", "dave", later)
	if len(th.strikes) > 2 {
		t.Errorf("strikes left = %d", len(th.strikes))
	}
}

func TestAnIPv6AddressCountsAsItsSlash64(t *testing.T) {
	for given, want := range map[string]string{
		"2001:db8:1:2:3:4:5:6": "2001:db8:1:2::/64",
		"2001:db8:1:2::ffff":   "2001:db8:1:2::/64",
		"fe80::1%eth0":         "fe80::/64",
		"203.0.113.7":          "203.0.113.7",
		"::ffff:203.0.113.7":   "203.0.113.7",
		"not an address":       "not an address",
	} {
		if got := Network(given); got != want {
			t.Errorf("Network(%q) = %q, want %q", given, got, want)
		}
	}

	// A new address in the same /64 for every guess is held up all the same.
	th := New()
	now := time.Now()
	for i := range freeForPair + 1 {
		th.Failed("2001:db8:1:2::"+strconv.Itoa(i+1), "dave", now)
	}
	if th.Wait("2001:db8:1:2::ffff", "dave", now) == 0 {
		t.Error("another address in the /64 isn't held up")
	}
	if th.Wait("2001:db8:1:3::1", "dave", now) != 0 {
		t.Error("the next /64 is held up")
	}
}
