// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 Dave O'Connor

package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/gerrowadat/andante/internal/store"
	"github.com/gerrowadat/andante/internal/store/storetest"
)

func TestAnAPITokenStopsWorkingWhenItExpires(t *testing.T) {
	s := storetest.New(t)
	ctx := t.Context()
	actor, _ := storetest.User(t, s, "dave", false)
	past, future := time.Now().Add(-time.Minute), time.Now().Add(time.Hour)

	gone, goneRaw, err := s.CreateAPIToken(ctx, actor, "gone", &past)
	if err != nil {
		t.Fatal(err)
	}
	later, laterRaw, err := s.CreateAPIToken(ctx, actor, "later", &future)
	if err != nil {
		t.Fatal(err)
	}
	if later.ExpiresAt == nil || !later.ExpiresAt.Equal(future.Truncate(time.Microsecond)) {
		t.Errorf("expires_at = %v, want %v", later.ExpiresAt, future)
	}
	if _, ok, err := s.AuthenticateAPIToken(ctx, goneRaw); err != nil || ok {
		t.Errorf("an expired token: %v, %v", ok, err)
	}
	if _, ok, err := s.AuthenticateAPIToken(ctx, laterRaw); err != nil || !ok {
		t.Errorf("a token that hasn't expired: %v, %v", ok, err)
	}

	// An expired token doesn't count as one left, so the last one that works can't go.
	if err := s.RevokeAPIToken(ctx, actor, later.ID); err != nil {
		t.Fatal(err)
	}
	tokens, err := s.ListAPITokens(ctx, actor, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range tokens {
		if token.Label != "gone" && token.RevokedAt == nil {
			if err := s.RevokeAPIToken(ctx, actor, token.ID); !errors.Is(err, store.ErrLastToken) {
				t.Errorf("revoking the last token that works, beside an expired one: %v", err)
			}
		}
	}
	// The expired one can always go, whatever's left.
	if err := s.RevokeAPIToken(ctx, actor, gone.ID); err != nil {
		t.Errorf("revoking an expired token: %v", err)
	}
}
