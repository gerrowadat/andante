// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 Dave O'Connor

package throttle

import (
	"strconv"
	"testing"
	"time"
)

func TestMissesRunOutAndComeBack(t *testing.T) {
	m := NewMisses(60)
	now := time.Now()
	for range 60 {
		if m.Wait("192.0.2.1", now) != 0 {
			t.Fatal("held up during the burst")
		}
		m.Missed("192.0.2.1", now)
	}
	wait := m.Wait("192.0.2.1", now)
	if wait <= 0 || wait > time.Minute {
		t.Errorf("wait after the burst = %s, want up to a minute", wait)
	}
	if m.Wait("192.0.2.2", now) != 0 {
		t.Error("another address is held up")
	}
	if m.Wait("192.0.2.1", now.Add(wait)) != 0 {
		t.Error("still held up once the wait is over")
	}
}

func TestMissesCountAnIPv6Slash64AsOne(t *testing.T) {
	m := NewMisses(5)
	now := time.Now()
	for i := range 5 {
		m.Missed("2001:db8::"+strconv.Itoa(i+1), now)
	}
	if m.Wait("2001:db8::ffff", now) == 0 {
		t.Error("a new address in the same /64 isn't held up")
	}
}

func TestMissesForgetQuietAddresses(t *testing.T) {
	m := NewMisses(10)
	now := time.Now()
	for i := range sweepAt {
		m.Missed("10.0."+strconv.Itoa(i/256)+"."+strconv.Itoa(i%256), now)
	}
	m.Missed("192.0.2.1", now.Add(2*time.Hour))
	if len(m.byNet) != 1 {
		t.Errorf("kept %d addresses after they went quiet", len(m.byNet))
	}
}
