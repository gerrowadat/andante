// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 Dave O'Connor

package throttle

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Misses limits how often an address can present a token that doesn't exist: a feed
// URL, an invite or an API token. Tokens are too long to guess, so this isn't about
// guessing. Each miss costs a database lookup, and this keeps a flood of them off the
// database. It's kept apart from Throttle, so that a feed reader polling a revoked feed
// URL from an office never holds up a login from it.
type Misses struct {
	mu      sync.Mutex
	perHour int
	byNet   map[string]*rate.Limiter
}

// NewMisses allows each address perHour misses an hour, in bursts of as many.
func NewMisses(perHour int) *Misses {
	return &Misses{perHour: max(perHour, 1), byNet: map[string]*rate.Limiter{}}
}

func (m *Misses) limiter(ip string) *rate.Limiter {
	key := Network(ip)
	limiter, ok := m.byNet[key]
	if !ok {
		limiter = rate.NewLimiter(rate.Limit(float64(m.perHour)/time.Hour.Seconds()), m.perHour)
		m.byNet[key] = limiter
	}
	return limiter
}

// Wait returns how long this address has to wait before presenting another token. It
// doesn't use anything up, because the token may well be a good one.
func (m *Misses) Wait(ip string, now time.Time) time.Duration {
	defer m.lock()()
	limiter, ok := m.byNet[Network(ip)]
	if !ok || limiter.TokensAt(now) >= 1 {
		return 0
	}
	// TokensAt is fractional, so this is how long until one whole miss is allowed.
	short := 1 - limiter.TokensAt(now)
	return time.Duration(short / float64(limiter.Limit()) * float64(time.Second))
}

// Missed records a token that didn't exist.
func (m *Misses) Missed(ip string, now time.Time) {
	defer m.lock()()
	m.limiter(ip).AllowN(now, 1)
	if len(m.byNet) > sweepAt {
		for key, limiter := range m.byNet {
			if limiter.TokensAt(now) >= float64(m.perHour) {
				delete(m.byNet, key)
			}
		}
	}
}

func (m *Misses) lock() (unlock func()) {
	m.mu.Lock()
	return m.mu.Unlock
}
