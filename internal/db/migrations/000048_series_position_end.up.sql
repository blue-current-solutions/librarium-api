-- SPDX-License-Identifier: AGPL-3.0-only
-- Copyright (C) 2026 FireBall1725

-- The last volume a series entry covers, for an omnibus or a bind-up.
--
-- A membership had one position, so a three-in-one could only be saved at
-- volume one. The span was derivable from book_contents, but only when every
-- volume it holds was its own record, which is not how anybody catalogues an
-- omnibus they bought as one book. The series then read "2 / 6 volumes" with
-- volumes two and three listed as missing beside the book that holds them.
--
-- Nullable: an ordinary book occupies one position and has no end. Strictly
-- after the start, because a span of one is no span and an end before the
-- start is a typo, not a claim about the run.
ALTER TABLE book_series ADD COLUMN position_end NUMERIC(6,1);

ALTER TABLE book_series
    ADD CONSTRAINT book_series_position_end_after_start
    CHECK (position_end IS NULL OR (
        position <> 'NaN'::numeric AND position_end <> 'NaN'::numeric
        AND position_end > position
    ));