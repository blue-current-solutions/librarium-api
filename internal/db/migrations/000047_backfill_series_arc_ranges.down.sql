-- SPDX-License-Identifier: AGPL-3.0-only
-- Copyright (C) 2026 FireBall1725
--
-- Deliberately a no-op.
--
-- The up migration fills in arc_id on rows that had none. Reversing it would
-- mean clearing arc_id on books inside an arc's range, and nothing here tells
-- an assignment this backfill made from one a person chose, before or after.
-- That query would throw away real choices to undo a derived value.
--
-- Rolling back past this point leaves the assignments in place. Older builds
-- read arc_id the same way, so those books simply show in their arc instead of
-- under "Unsorted".

SELECT 1;
