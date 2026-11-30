// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 Dave O'Connor

package throttle

import "sync"

// Running limits how many of something each person can have going at once, such as
// looking at sites to add. The website and the API share one, so that using both
// doesn't double it.
type Running struct {
	mu   sync.Mutex
	each int
	by   map[int64]int
}

// NewRunning allows each person each at once.
func NewRunning(each int) *Running {
	return &Running{each: max(each, 1), by: map[int64]int{}}
}

// Start takes a place for this person, or reports that they have no more. Each Start
// that succeeds needs an End.
func (r *Running) Start(person int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.by[person] >= r.each {
		return false
	}
	r.by[person]++
	return true
}

// End gives a place back.
func (r *Running) End(person int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.by[person]--; r.by[person] <= 0 {
		delete(r.by, person)
	}
}

// Each is how many one person can have going.
func (r *Running) Each() int { return r.each }
