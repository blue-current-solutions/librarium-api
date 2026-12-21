// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725

package db

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestBackfillSeriesArcRanges runs migration 47 over a series written before
// it: owned volumes with no arc whose position sits inside an arc's volume
// range, which the series page showed under "Unsorted".
func TestBackfillSeriesArcRanges(t *testing.T) {
	withScratchDatabase(t, func(dsn string) {
		ctx := context.Background()
		migrateTo(t, dsn, 46)

		pool, err := pgxpool.New(ctx, dsn)
		if err != nil {
			t.Fatalf("connecting: %v", err)
		}
		defer pool.Close()

		exec := func(q string, args ...any) {
			t.Helper()
			if _, err := pool.Exec(ctx, q, args...); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}

		var mediaType uuid.UUID
		if err := pool.QueryRow(ctx, `SELECT id FROM media_types ORDER BY name LIMIT 1`).Scan(&mediaType); err != nil {
			t.Fatalf("no media types seeded: %v", err)
		}
		user, lib, series := uuid.New(), uuid.New(), uuid.New()
		exec(`INSERT INTO users (id, username, display_name, email) VALUES ($1, 'arcs', 'arcs', 'arcs@example.test')`, user)
		exec(`INSERT INTO libraries (id, name, slug, owner_id) VALUES ($1, 'arcs', 'arcs', $2)`, lib, user)
		exec(`INSERT INTO series (id, library_id, name) VALUES ($1, $2, 'arcs')`, series, lib)

		first, second, side, unbounded := uuid.New(), uuid.New(), uuid.New(), uuid.New()
		exec(`INSERT INTO series_arcs (id, series_id, name, position, vol_start, vol_end) VALUES
			($1, $5, 'First Saga',  1,  1,  5),
			($2, $5, 'Second Saga', 2,  6, 10),
			($3, $5, 'Side Story',  3,  9, 12),
			($4, $5, 'No bounds',   4, NULL, NULL)`,
			first, second, side, unbounded, series)

		// position -> arc_id before the migration
		rows := []struct {
			pos float64
			arc *uuid.UUID
		}{
			{1, &first},     // manual, matches its range
			{2, &second},    // manual, out of range: must stay
			{3, nil},        // First Saga
			{5.5, nil},      // between ranges: stays unsorted
			{7, nil},        // Second Saga
			{9, nil},        // Second Saga and Side Story both cover it
			{11, nil},       // Side Story only
			{20, nil},       // no arc covers it
			{4, &unbounded}, // manual into an arc with no bounds
		}
		book := map[float64]uuid.UUID{}
		for _, r := range rows {
			id := uuid.New()
			book[r.pos] = id
			exec(`INSERT INTO books (id, title, media_type_id) VALUES ($1, $2, $3)`, id, fmt.Sprintf("vol %g", r.pos), mediaType)
			exec(`INSERT INTO book_series (book_id, series_id, position, arc_id) VALUES ($1, $2, $3, $4)`, id, series, r.pos, r.arc)
		}

		if err := Migrate(dsn); err != nil {
			t.Fatalf("migrating: %v", err)
		}

		want := map[float64]*uuid.UUID{
			1: &first, 2: &second, 3: &first, 5.5: nil, 7: &second,
			9: nil, 11: &side, 20: nil, 4: &unbounded,
		}
		for pos, w := range want {
			var got *uuid.UUID
			if err := pool.QueryRow(ctx, `SELECT arc_id FROM book_series WHERE book_id = $1`, book[pos]).Scan(&got); err != nil {
				t.Fatalf("reading vol %g: %v", pos, err)
			}
			switch {
			case w == nil && got != nil:
				t.Errorf("vol %g: arc %s, want unsorted", pos, *got)
			case w != nil && got == nil:
				t.Errorf("vol %g: unsorted, want arc %s", pos, *w)
			case w != nil && *got != *w:
				t.Errorf("vol %g: arc %s, want %s", pos, *got, *w)
			}
		}
	})
}
