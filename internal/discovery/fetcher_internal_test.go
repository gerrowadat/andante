// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 Dave O'Connor

package discovery

import "testing"

// A host forgotten between being found and having its slot taken mustn't be used,
// or a request on it and one on its replacement would go at once.
func TestAcquireSkipsAForgottenHost(t *testing.T) {
	const key = "https://a.example"
	f := NewFetcher(FetcherOptions{})
	var first *hostState
	f.found = func(string) {
		if first != nil {
			return
		}
		f.mu.Lock()
		first = f.hosts[key]
		delete(f.hosts, key) // As forgetIdle would.
		f.mu.Unlock()
	}

	h, err := f.acquire(t.Context(), key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { <-h.slot }()
	f.mu.Lock()
	defer f.mu.Unlock()
	if h == first || f.hosts[key] != h {
		t.Error("acquire went on with a host that had been forgotten")
	}
	if len(first.slot) != 0 {
		t.Error("acquire kept the forgotten host's slot")
	}
}
