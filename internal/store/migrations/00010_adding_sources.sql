-- SPDX-License-Identifier: Apache-2.0
-- Copyright (C) 2026 Dave O'Connor

-- +goose Up
-- Who can add sources, admins or everyone, and how many someone who isn't an admin can
-- add a day. Adding one points the crawler at a site, and sources are shared.
ALTER TABLE settings
    ADD COLUMN who_can_add_sources text NOT NULL DEFAULT 'users' CHECK (who_can_add_sources IN ('admins', 'users')),
    ADD COLUMN source_limit integer NOT NULL DEFAULT 20 CHECK (source_limit >= 0);

-- The sources each person added in the last day, for source_limit. Older rows are
-- deleted as the next one is added.
CREATE TABLE source_additions (
    id      bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    at      timestamptz NOT NULL
);
CREATE INDEX source_additions_user_at ON source_additions (user_id, at);

-- +goose Down
DROP TABLE source_additions;
ALTER TABLE settings DROP COLUMN source_limit, DROP COLUMN who_can_add_sources;
