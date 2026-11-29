// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 Dave O'Connor

package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gerrowadat/andante/internal/store/db"
	"github.com/jackc/pgx/v5"
)

// Who can add sources.
const (
	SourcesByAdmins = "admins"
	SourcesByUsers  = "users"
)

// SourceAdditionWindow is how far back the limit on adding sources counts.
const SourceAdditionWindow = 24 * time.Hour

// MaxSourceLimit is the most source_limit can be, as the API's schema says.
const MaxSourceLimit = 10000

var (
	// ErrBadSourceSettings is a setting for adding sources that can't be.
	ErrBadSourceSettings = errors.New("who can add sources is admins or users, and the limit is 0 to 10000")
	// ErrSourceLimit is someone who has added as many sources as they can for now.
	ErrSourceLimit = errors.New("you've added as many sources as you can for today")
)

// SourceSettings says who can add sources and how many.
type SourceSettings struct {
	// Who is SourcesByAdmins or SourcesByUsers.
	Who string
	// Limit is how many sources a user, not an admin, can add in SourceAdditionWindow.
	Limit int32
}

// GetSourceSettings returns who can add sources.
func (s *Store) GetSourceSettings(ctx context.Context) (SourceSettings, error) {
	row, err := s.queries.GetSourceSettings(ctx)
	if err != nil {
		return SourceSettings{}, fmt.Errorf("read settings: %w", err)
	}
	return SourceSettings{Who: row.WhoCanAddSources, Limit: row.SourceLimit}, nil
}

// SetSourceSettings changes who can add sources. A nil leaves that setting as it is.
func (s *Store) SetSourceSettings(ctx context.Context, who *string, limit *int32) error {
	if who != nil && *who != SourcesByAdmins && *who != SourcesByUsers {
		return fmt.Errorf("who can add sources is %q: %w", *who, ErrBadSourceSettings)
	}
	if limit != nil && (*limit < 0 || *limit > MaxSourceLimit) {
		return fmt.Errorf("source limit %d: %w", *limit, ErrBadSourceSettings)
	}
	if err := s.queries.SetSourceSettings(ctx, db.SetSourceSettingsParams{WhoCanAddSources: who, SourceLimit: limit}); err != nil {
		return fmt.Errorf("change settings: %w", err)
	}
	return nil
}

// ReserveSourceAddition counts a source someone is about to add against their limit,
// or returns ErrSourceLimit. If adding it then fails, ReleaseSourceAddition gives the
// place back. It's for people who aren't admins: admins have no limit.
func (s *Store) ReserveSourceAddition(ctx context.Context, actor Actor, limit int32, now time.Time) (int64, error) {
	var id int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		// One at a time for each person, so that two can't both take the last place.
		if err := q.LockUser(ctx, actor.UserID); err != nil {
			return err
		}
		if err := q.ForgetSourceAdditions(ctx, db.ForgetSourceAdditionsParams{UserID: actor.UserID, At: now.Add(-SourceAdditionWindow)}); err != nil {
			return err
		}
		count, err := q.CountSourceAdditions(ctx, actor.UserID)
		if err != nil {
			return err
		}
		if count >= limit {
			return ErrSourceLimit
		}
		id, err = q.InsertSourceAddition(ctx, db.InsertSourceAdditionParams{UserID: actor.UserID, At: now})
		return err
	})
	if errors.Is(err, ErrSourceLimit) {
		return 0, ErrSourceLimit
	}
	if err != nil {
		return 0, fmt.Errorf("reserve a source: %w", err)
	}
	return id, nil
}

// ReleaseSourceAddition gives back a place ReserveSourceAddition took, for a source
// that wasn't added after all.
func (s *Store) ReleaseSourceAddition(ctx context.Context, id int64) error {
	if err := s.queries.DeleteSourceAddition(ctx, id); err != nil {
		return fmt.Errorf("release a source: %w", err)
	}
	return nil
}
