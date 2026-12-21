// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725

package service

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/fireball1725/librarium-api/internal/repository"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// An owned volume lands in the arc whose volume range covers it, the same arc
// the series page already draws the missing volumes beside it in, instead of
// under "Unsorted". A placement someone made by hand is never moved.
//
// Skipped unless LIBRARIUM_TEST_DSN is set. Makes its own user, library,
// series and books, and removes them.
func TestSeriesArcRangesAssignUnsortedBooks(t *testing.T) {
	dsn := os.Getenv("LIBRARIUM_TEST_DSN")
	if dsn == "" {
		t.Skip("set LIBRARIUM_TEST_DSN to run")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connecting: %v", err)
	}
	t.Cleanup(pool.Close) // not defer: defers run before cleanups

	run := uuid.NewString()[:8]
	var mediaType uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM media_types ORDER BY name LIMIT 1`).Scan(&mediaType); err != nil {
		t.Skipf("no media types: %v", err)
	}
	user, lib := uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, username, display_name, email) VALUES ($1, $2, $3, $4)`,
		user, "arcs-"+run, "arcs fixture", run+"@example.test"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO libraries (id, name, slug, owner_id) VALUES ($1, $2, $3, $4)`,
		lib, "arcs fixture "+run, "arcs-"+run, user); err != nil {
		t.Fatal(err)
	}
	vol := map[int]uuid.UUID{}
	for _, n := range []int{1, 2, 3, 4, 7, 9, 12} {
		id := uuid.New()
		if _, err := pool.Exec(ctx, `INSERT INTO books (id, title, media_type_id) VALUES ($1, $2, $3)`,
			id, fmt.Sprintf("Arcs %s vol %d", run, n), mediaType); err != nil {
			t.Fatal(err)
		}
		vol[n] = id
	}
	t.Cleanup(func() {
		ids := make([]uuid.UUID, 0, len(vol))
		for _, id := range vol {
			ids = append(ids, id)
		}
		for _, step := range []struct {
			q    string
			args []any
		}{
			{`DELETE FROM libraries WHERE id = $1`, []any{lib}}, // cascades series, arcs, book_series
			{`DELETE FROM books WHERE id = ANY($1)`, []any{ids}},
			{`DELETE FROM users WHERE id = $1`, []any{user}},
		} {
			if _, err := pool.Exec(ctx, step.q, step.args...); err != nil {
				t.Logf("cleanup: %v", err)
			}
		}
	})

	seriesRepo := repository.NewSeriesRepo(pool)
	svc := NewSeriesService(seriesRepo, repository.NewSeriesArcRepo(pool), repository.NewSeriesVolumesRepo(pool), repository.NewTagRepo(pool))
	ser, err := svc.CreateSeries(ctx, lib, user, SeriesRequest{Name: "Arcs fixture " + run, Status: "ongoing"})
	if err != nil {
		t.Fatal(err)
	}

	arcOf := func(n int) *uuid.UUID {
		t.Helper()
		var id *uuid.UUID
		if err := pool.QueryRow(ctx, `SELECT arc_id FROM book_series WHERE series_id = $1 AND book_id = $2`,
			ser.ID, vol[n]).Scan(&id); err != nil {
			t.Fatalf("reading arc of vol %d: %v", n, err)
		}
		return id
	}
	expect := func(step string, n int, want *uuid.UUID) {
		t.Helper()
		got := arcOf(n)
		switch {
		case want == nil && got != nil:
			t.Errorf("%s: vol %d in arc %s, want unsorted", step, n, *got)
		case want != nil && got == nil:
			t.Errorf("%s: vol %d unsorted, want arc %s", step, n, *want)
		case want != nil && *got != *want:
			t.Errorf("%s: vol %d in arc %s, want %s", step, n, *got, *want)
		}
	}
	f := func(v float64) *float64 { return &v }

	// Books already in the series before any arc exists.
	for _, n := range []int{1, 2, 3, 7} {
		if err := svc.UpsertSeriesBook(ctx, ser.ID, vol[n], float64(n), nil); err != nil {
			t.Fatal(err)
		}
	}
	second, err := svc.CreateSeriesArc(ctx, ser.ID, SeriesArcRequest{Name: "Second Saga", Position: 2, VolStart: f(6), VolEnd: f(10)})
	if err != nil {
		t.Fatal(err)
	}
	// Vol 2 is placed in Second Saga by hand, out of its range.
	if err := svc.UpsertSeriesBook(ctx, ser.ID, vol[2], 2, &second.ID); err != nil {
		t.Fatal(err)
	}

	first, err := svc.CreateSeriesArc(ctx, ser.ID, SeriesArcRequest{Name: "First Saga", Position: 1, VolStart: f(1), VolEnd: f(5)})
	if err != nil {
		t.Fatal(err)
	}
	if first.BookCount != 2 {
		t.Errorf("First Saga book_count = %d right after creation, want 2 (vols 1 and 3)", first.BookCount)
	}
	expect("create arc", 1, &first.ID)
	expect("create arc never moves a manual placement", 2, &second.ID)
	expect("create arc", 3, &first.ID)
	expect("arc created earlier", 7, &second.ID)

	// Adding a book inside a range files it; outside every range leaves it.
	if err := svc.UpsertSeriesBook(ctx, ser.ID, vol[9], 9, nil); err != nil {
		t.Fatal(err)
	}
	expect("add book in range", 9, &second.ID)
	if err := svc.UpsertSeriesBook(ctx, ser.ID, vol[12], 12, nil); err != nil {
		t.Fatal(err)
	}
	expect("add book out of range", 12, nil)

	// An explicit clear wins, and re-saving the same position (what the book
	// edit form does) doesn't undo it.
	if err := svc.UpsertSeriesBook(ctx, ser.ID, vol[3], 3, &uuid.Nil); err != nil {
		t.Fatal(err)
	}
	expect("explicit clear", 3, nil)
	if err := svc.UpsertSeriesBook(ctx, ser.ID, vol[3], 3, nil); err != nil {
		t.Fatal(err)
	}
	expect("re-save same position", 3, nil)

	// Renaming an arc doesn't re-run its range either.
	if _, err := svc.UpdateSeriesArc(ctx, first.ID, SeriesArcRequest{Name: "First Saga (renamed)", Position: 1, VolStart: f(1), VolEnd: f(5)}); err != nil {
		t.Fatal(err)
	}
	expect("rename arc", 3, nil)

	// Widening Second Saga's range picks up vol 12.
	if _, err := svc.UpdateSeriesArc(ctx, second.ID, SeriesArcRequest{Name: "Second Saga", Position: 2, VolStart: f(6), VolEnd: f(12)}); err != nil {
		t.Fatal(err)
	}
	expect("widen range", 12, &second.ID)

	// A position two arcs both cover is left unsorted rather than guessed.
	if _, err := svc.CreateSeriesArc(ctx, ser.ID, SeriesArcRequest{Name: "Overlap", Position: 3, VolStart: f(4), VolEnd: f(8)}); err != nil {
		t.Fatal(err)
	}
	if err := svc.UpsertSeriesBook(ctx, ser.ID, vol[4], 4, nil); err != nil {
		t.Fatal(err)
	}
	expect("overlapping ranges", 4, nil)

	// Moving an unsorted book into a range files it.
	if err := svc.UpsertSeriesBook(ctx, ser.ID, vol[3], 2.5, nil); err != nil {
		t.Fatal(err)
	}
	expect("move into range", 3, &first.ID)
}
