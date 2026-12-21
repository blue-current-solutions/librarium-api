-- SPDX-License-Identifier: AGPL-3.0-only
-- Copyright (C) 2026 FireBall1725

-- Export or back up stored span ends before rollback; schema 46 has no
-- column for them. Memberships, starts and arc assignments are untouched.
ALTER TABLE book_series DROP CONSTRAINT IF EXISTS book_series_position_end_after_start;
ALTER TABLE book_series DROP COLUMN IF EXISTS position_end;