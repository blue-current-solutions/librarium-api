-- SPDX-License-Identifier: AGPL-3.0-only
-- Copyright (C) 2026 FireBall1725
--
-- Files existing books into the arc whose volume range covers them.
--
-- Until now an arc's vol_start/vol_end only steered where the series page drew
-- missing volumes. Owned books got an arc only when someone picked one, or
-- when an AI arc proposal was accepted, and then only for books already in the
-- series at that moment. So a series could show missing vol 4 inside "First
-- Saga" while the owned vol 3 next to it sat under "Unsorted". The API now
-- assigns by range when an arc is created or its range changes and when a book
-- is added or moved; this brings the data written before that into line.
--
-- The rule matches SeriesArcRepo.AssignUnsortedByRange:
--   * only rows with no arc are touched, so a manual assignment stays put;
--   * an arc needs both bounds to claim anything;
--   * a position covered by two or more arcs is left unassigned, not guessed.

UPDATE book_series bs
SET arc_id = m.arc_id
FROM (
    SELECT u.book_id, u.series_id, (array_agg(a.id))[1] AS arc_id
    FROM book_series u
    JOIN series_arcs a
      ON a.series_id = u.series_id
     AND a.vol_start IS NOT NULL
     AND a.vol_end   IS NOT NULL
     AND u.position BETWEEN a.vol_start AND a.vol_end
    WHERE u.arc_id IS NULL
    GROUP BY u.book_id, u.series_id
    HAVING COUNT(*) = 1
) m
WHERE bs.book_id = m.book_id
  AND bs.series_id = m.series_id
  AND bs.arc_id IS NULL;
