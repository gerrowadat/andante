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

func TestSourceSettings(t *testing.T) {
	s := storetest.New(t)
	ctx := t.Context()
	got, err := s.GetSourceSettings(ctx)
	if err != nil || got != (store.SourceSettings{Who: store.SourcesByUsers, Limit: 20}) {
		t.Errorf("to start with = %+v, %v", got, err)
	}
	admins, limit := store.SourcesByAdmins, int32(3)
	if err := s.SetSourceSettings(ctx, &admins, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSourceSettings(ctx, nil, &limit); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetSourceSettings(ctx); err != nil || got != (store.SourceSettings{Who: store.SourcesByAdmins, Limit: 3}) {
		t.Errorf("after changing = %+v, %v", got, err)
	}
	if tooMany := int32(store.MaxSourceLimit + 1); !errors.Is(s.SetSourceSettings(ctx, nil, &tooMany), store.ErrBadSourceSettings) {
		t.Error("accepted a limit over MaxSourceLimit")
	}
	bad, negative := "everyone", int32(-1)
	if err := s.SetSourceSettings(ctx, &bad, nil); !errors.Is(err, store.ErrBadSourceSettings) {
		t.Errorf("a who that isn't one = %v", err)
	}
	if err := s.SetSourceSettings(ctx, nil, &negative); !errors.Is(err, store.ErrBadSourceSettings) {
		t.Errorf("a negative limit = %v", err)
	}
}

func TestTheSourceLimitCountsTheLastDay(t *testing.T) {
	s := storetest.New(t)
	ctx := t.Context()
	dave, _ := storetest.User(t, s, "dave", false)
	alex, _ := storetest.User(t, s, "alex", false)
	now := time.Now()

	first, err := s.ReserveSourceAddition(ctx, dave, 2, now.Add(-23*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReserveSourceAddition(ctx, dave, 2, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReserveSourceAddition(ctx, dave, 2, now); !errors.Is(err, store.ErrSourceLimit) {
		t.Errorf("a third in a day = %v, want ErrSourceLimit", err)
	}
	if _, err := s.ReserveSourceAddition(ctx, alex, 2, now); err != nil {
		t.Errorf("someone else = %v", err)
	}
	// One that didn't get added gives its place back.
	if err := s.ReleaseSourceAddition(ctx, first); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReserveSourceAddition(ctx, dave, 2, now); err != nil {
		t.Errorf("after giving one back = %v", err)
	}
	// A day on, the earlier ones no longer count.
	if _, err := s.ReserveSourceAddition(ctx, dave, 2, now.Add(25*time.Hour)); err != nil {
		t.Errorf("a day later = %v", err)
	}
	if _, err := s.ReserveSourceAddition(ctx, dave, 0, now); !errors.Is(err, store.ErrSourceLimit) {
		t.Errorf("a limit of 0 = %v", err)
	}
}
