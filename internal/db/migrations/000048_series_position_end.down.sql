-- SPDX-License-Identifier: AGPL-3.0-only
-- Copyright (C) 2026 FireBall1725

-- Schema 47 cannot represent spans. Lock before checking so a concurrent
-- upsert cannot add a span before DROP. Preflight before running the down
-- migration: golang-migrate marks rejected attempts dirty even if SQL rolls back.
LOCK TABLE book_series IN ACCESS EXCLUSIVE MODE;
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM book_series WHERE position_end IS NOT NULL) THEN
        RAISE EXCEPTION 'Cannot downgrade with stored series spans; keep schema 48 or export and explicitly clear the spans first';
    END IF;
END
$$;

ALTER TABLE book_series DROP CONSTRAINT IF EXISTS book_series_position_end_after_start;
ALTER TABLE book_series DROP COLUMN IF EXISTS position_end;