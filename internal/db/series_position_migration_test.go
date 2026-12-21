// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725

package db

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestSeriesPositionEndUpgradeAndRollback(t *testing.T) {
	withScratchDatabase(t, func(dsn string) {
		ctx := context.Background()
		migrateTo(t, dsn, 46)
		conn, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close(ctx) }()
		exec := func(q string, args ...any) {
			t.Helper()
			if _, err := conn.Exec(ctx, q, args...); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		user, lib, series, arc := uuid.New(), uuid.New(), uuid.New(), uuid.New()
		explicit, unsorted := uuid.New(), uuid.New()
		exec(`INSERT INTO users (id, username, display_name, email) VALUES ($1, 'migration-series', 'Migration', 'migration-series@example.test')`, user)
		exec(`INSERT INTO libraries (id, name, slug, owner_id) VALUES ($1, 'Series', 'migration-series', $2)`, lib, user)
		exec(`INSERT INTO series (id, library_id, name) VALUES ($1, $2, 'Migration series')`, series, lib)
		exec(`INSERT INTO series_arcs (id, series_id, name, vol_start, vol_end) VALUES ($1, $2, 'Arc', 1, 3)`, arc, series)
		exec(`INSERT INTO books (id, title, media_type_id)
         SELECT fixture.id, fixture.title, mt.id FROM (VALUES ($1::uuid,'Explicit'),($2::uuid,'Unsorted')) AS fixture(id,title)
         CROSS JOIN (SELECT id FROM media_types LIMIT 1) mt`, explicit, unsorted)
		exec(`INSERT INTO book_series (book_id, series_id, position, arc_id) VALUES ($1, $3, 5, $4), ($2, $3, 1.5, NULL)`, explicit, unsorted, series, arc)

		checkRows := func(version int, wantEnd *float64) {
			t.Helper()
			if got, dirty := readVersion(t, dsn); got != version || dirty {
				t.Fatalf("version=%d dirty=%t; want clean %d", got, dirty, version)
			}
			for _, row := range []struct {
				book     uuid.UUID
				position float64
				arc      *uuid.UUID
				end      *float64
			}{
				{explicit, 5, &arc, nil}, {unsorted, 1.5, nil, wantEnd},
			} {
				var position float64
				var a *uuid.UUID
				if err := conn.QueryRow(ctx, `SELECT position, arc_id FROM book_series WHERE book_id=$1 AND series_id=$2`, row.book, series).Scan(&position, &a); err != nil {
					t.Fatal(err)
				}
				if position != row.position || (a == nil) != (row.arc == nil) || a != nil && *a != *row.arc {
					t.Fatalf("membership %s changed: position=%g arc=%v", row.book, position, a)
				}
				if version == 48 {
					var end *float64
					if err := conn.QueryRow(ctx, `SELECT position_end FROM book_series WHERE book_id=$1 AND series_id=$2`, row.book, series).Scan(&end); err != nil {
						t.Fatal(err)
					}
					if (end == nil) != (row.end == nil) || end != nil && *end != *row.end {
						t.Fatalf("membership %s: end=%v want %v", row.book, end, row.end)
					}
				}
			}
		}
		if err := Migrate(dsn); err != nil {
			t.Fatal(err)
		}
		checkRows(48, nil) // Direct upgrade from schema 46.
		exec(`UPDATE book_series SET position_end=3.5 WHERE book_id=$1`, unsorted)
		wantEnd := 3.5
		checkRows(48, &wantEnd)
		for _, end := range []string{"1.51", "1.4", "NaN"} {
			_, err := conn.Exec(ctx, `UPDATE book_series SET position_end=($2::text)::numeric WHERE book_id=$1`, unsorted, end)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "book_series_position_end_after_start" {
				t.Fatalf("position_end %s: want check violation, got %v", end, err)
			}
		}
		down, err := migrationsFS.ReadFile("migrations/000048_series_position_end.down.sql")
		if err != nil {
			t.Fatal(err)
		}
		// Use the same single SQL batch as golang-migrate, without setting
		// its dirty marker: the SQL must refuse and leave the span intact.
		if _, err := conn.Exec(ctx, string(down)); err == nil || !strings.Contains(err.Error(), "Cannot downgrade with stored series spans") {
			t.Fatalf("want downgrade guard, got %v", err)
		}
		checkRows(48, &wantEnd)
		exec(`UPDATE book_series SET position_end=NULL WHERE book_id=$1`, unsorted)
		migrateTo(t, dsn, 47)
		checkRows(47, nil)
		var exists bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema='public' AND table_name='book_series' AND column_name='position_end')`).Scan(&exists); err != nil || exists {
			t.Fatalf("rollback left position_end present=%t, err=%v", exists, err)
		}
		if err := Migrate(dsn); err != nil {
			t.Fatal(err)
		}
		checkRows(48, nil) // Upgrade from the #7 schema with existing rows.
		migrateTo(t, dsn, 46)
		checkRows(46, nil)
	})
}
