// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 Dave O'Connor

package throttle

import "testing"

func TestRunningIsPerPerson(t *testing.T) {
	r := NewRunning(2)
	for range 2 {
		if !r.Start(1) {
			t.Fatal("refused within the limit")
		}
	}
	if r.Start(1) {
		t.Error("allowed a third")
	}
	if !r.Start(2) {
		t.Error("someone else was refused")
	}
	r.End(1)
	if !r.Start(1) {
		t.Error("refused after one ended")
	}
	r.End(1)
	r.End(1)
	r.End(2)
	if len(r.by) != 0 {
		t.Errorf("kept %v after everything ended", r.by)
	}
}
