-- SPDX-License-Identifier: AGPL-3.0-only
-- Copyright (C) 2026 FireBall1725

-- An opted-in proposal scans only Unsorted memberships in the target series.
-- Do not infer or rewrite existing assignments during the migration.
CREATE INDEX idx_book_series_unsorted ON book_series (series_id) WHERE arc_id IS NULL;
