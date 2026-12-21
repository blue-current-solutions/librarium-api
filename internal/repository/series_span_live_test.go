// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725

package repository

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// spanFixture is a series with a run length and a way to put held books in it.
type spanFixture struct {
	pool      *pgxpool.Pool
	ctx       context.Context
	repo      *SeriesRepo
	libraryID uuid.UUID
	seriesID  uuid.UUID
	mediaType uuid.UUID
}

func newSpanFixture(t *testing.T, name string, total int) *spanFixture {
	t.Helper()
	pool, ctx := tiersPool(t)
	f := &spanFixture{pool: pool, ctx: ctx, repo: NewSeriesRepo(pool), seriesID: uuid.New()}
	if err := pool.QueryRow(ctx, `SELECT id FROM libraries LIMIT 1`).Scan(&f.libraryID); err != nil {
		t.Fatalf("no library: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM media_types LIMIT 1`).Scan(&f.mediaType); err != nil {
		t.Fatalf("no media type: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO series (id, library_id, name, total_count) VALUES ($1, $2, $3, $4)`,
		f.seriesID, f.libraryID, name, total); err != nil {
		t.Fatalf("creating the series: %v", err)
	}
	t.Cleanup(func() {
		// Promotion makes books of its own; take them with the series.
		_, _ = pool.Exec(ctx, `
			DELETE FROM books WHERE id IN (
				SELECT book_id FROM series_volumes WHERE series_id = $1 AND book_id IS NOT NULL
			)`, f.seriesID)
		_, _ = pool.Exec(ctx, `DELETE FROM series WHERE id = $1`, f.seriesID)
	})
	return f
}

// hold makes a book, gives this library a copy, and places it in the series
// through UpsertBook, which is the path the API takes.
func (f *spanFixture) hold(t *testing.T, title string, position float64, end *float64) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := f.pool.Exec(f.ctx,
		`INSERT INTO books (id, title, media_type_id) VALUES ($1, $2, $3)`,
		id, title, f.mediaType); err != nil {
		t.Fatalf("creating %s: %v", title, err)
	}
	t.Cleanup(func() {
		_, _ = f.pool.Exec(f.ctx, `DELETE FROM copies WHERE book_id = $1`, id)
		_, _ = f.pool.Exec(f.ctx, `DELETE FROM books WHERE id = $1`, id)
	})
	if _, err := f.pool.Exec(f.ctx,
		`INSERT INTO copies (id, library_id, book_id) VALUES ($1, $2, $3)`,
		uuid.New(), f.libraryID, id); err != nil {
		t.Fatalf("holding %s: %v", title, err)
	}
	span := SpanEnd{}
	if end != nil {
		span = SpanEnd{Set: true, Value: end}
	}
	if err := f.repo.UpsertBook(f.ctx, f.seriesID, id, position, span, nil); err != nil {
		t.Fatalf("placing %s: %v", title, err)
	}
	return id
}

func (f *spanFixture) bookCount(t *testing.T) int {
	t.Helper()
	got, err := f.repo.FindByID(f.ctx, f.seriesID, uuid.Nil)
	if err != nil {
		t.Fatalf("reading the series: %v", err)
	}
	return got.BookCount
}

func (f *spanFixture) storedEnd(t *testing.T, bookID uuid.UUID) *float64 {
	t.Helper()
	var end *float64
	if err := f.pool.QueryRow(f.ctx,
		`SELECT position_end FROM book_series WHERE book_id = $1 AND series_id = $2`,
		bookID, f.seriesID).Scan(&end); err != nil {
		t.Fatalf("reading the stored end: %v", err)
	}
	return end
}

func ptr(v float64) *float64 { return &v }

func TestDerivedContainerEndIsNotAStoredSpan(t *testing.T) {
	f := newSpanFixture(t, "ZZ sparse container", 5)
	container := f.hold(t, "ZZ sparse container volume", 1, nil)
	inside := f.hold(t, "ZZ fractional insert", 3.5, nil)
	if _, err := f.pool.Exec(f.ctx, `INSERT INTO book_contents (container_id, contained_id, position) VALUES ($1,$2,1)`, container, inside); err != nil {
		t.Fatal(err)
	}
	if got := f.bookCount(t); got != 2 {
		t.Fatalf("sparse container count = %d, want 2", got)
	}
	entries, err := f.repo.ListBooks(f.ctx, f.seriesID, uuid.Nil)
	if err != nil || len(entries) != 2 {
		t.Fatalf("listing entries: got %d, err %v", len(entries), err)
	}
	entry := entries[0]
	if entry.BookID != container || entry.PositionEnd != 3.5 || entry.StoredPositionEnd != nil ||
		len(entry.ContainedPositions) != 1 || entry.ContainedPositions[0] != 3.5 {
		t.Fatalf("unexpected container entry: %+v", entry)
	}
	refs, err := f.repo.GetSeriesForBook(f.ctx, f.libraryID, container)
	if err != nil || len(refs) != 1 || refs[0].PositionEnd == nil || *refs[0].PositionEnd != 3.5 || refs[0].StoredPositionEnd != nil {
		t.Fatalf("unexpected container refs: %+v, %v", refs, err)
	}
}

// An omnibus bought as one book covers every volume it prints.
//
// The reported case: a six-volume run holding "Vols. 1-3", a single volume one
// and volume four read "2 / 6 volumes", with two and three listed as missing.
// The omnibus could only be saved at volume one, and the derived span needed
// every volume inside it to be a record of its own.
func TestAStoredSpanCoversTheVolumesItPrints(t *testing.T) {
	f := newSpanFixture(t, "ZZ stored span series", 6)

	omnibus := f.hold(t, "ZZ span Vols. 1-3", 1, ptr(3))
	single := f.hold(t, "ZZ span Vol. 1", 1, nil)
	f.hold(t, "ZZ span Vol. 4", 4, nil)

	if got := f.bookCount(t); got != 4 {
		t.Errorf("the series counts %d volumes, want 4: one to three from the omnibus, and four", got)
	}

	entries, err := f.repo.ListBooks(f.ctx, f.seriesID, uuid.Nil)
	if err != nil {
		t.Fatalf("listing the series: %v", err)
	}
	for _, e := range entries {
		want := 0.0
		if e.BookID == omnibus {
			want = 3
		}
		if e.PositionEnd != want {
			t.Errorf("%s ends at %v, want %v", e.Title, e.PositionEnd, want)
		}
	}

	refs, err := f.repo.GetSeriesForBook(f.ctx, f.libraryID, omnibus)
	if err != nil {
		t.Fatalf("reading the omnibus' series: %v", err)
	}
	if len(refs) != 1 || refs[0].PositionEnd == nil || *refs[0].PositionEnd != 3 {
		t.Errorf("the omnibus' membership reads %+v, want one ending at 3", refs)
	}
	refs, err = f.repo.GetSeriesForBook(f.ctx, f.libraryID, single)
	if err != nil {
		t.Fatalf("reading the single's series: %v", err)
	}
	if len(refs) != 1 || refs[0].PositionEnd != nil {
		t.Errorf("the single's membership reads %+v, want no end", refs)
	}
}

// A span ending on a half position covers its whole volumes and that end, and
// nothing else in between: "1-2.5" holds volumes one and two and the side
// story, not a 1.5 nobody numbered.
func TestASpanCountsWholeVolumesAndItsEnds(t *testing.T) {
	f := newSpanFixture(t, "ZZ half span series", 3)
	f.hold(t, "ZZ half span 1-2.5", 1, ptr(2.5))
	if got := f.bookCount(t); got != 3 {
		t.Errorf("the series counts %d volumes, want 3 (1, 2 and 2.5)", got)
	}
}

// The end has three states on an upsert, and the one that matters is "not
// mentioned": auto-match, bulk create and the arc picker place a book without
// knowing it is an omnibus, and must not undo that.
func TestUpsertKeepsAStoredEndUnlessToldOtherwise(t *testing.T) {
	f := newSpanFixture(t, "ZZ upsert span series", 6)
	omnibus := f.hold(t, "ZZ upsert Vols. 1-3", 1, ptr(3))

	if err := f.repo.UpsertBook(f.ctx, f.seriesID, omnibus, 1, SpanEnd{}, nil); err != nil {
		t.Fatalf("re-placing without an end: %v", err)
	}
	if end := f.storedEnd(t, omnibus); end == nil || *end != 3 {
		t.Errorf("re-placing without an end left %v, want 3", end)
	}

	// Moving the start past the end drops the end rather than failing the
	// write over a field the caller never sent.
	if err := f.repo.UpsertBook(f.ctx, f.seriesID, omnibus, 3, SpanEnd{}, nil); err != nil {
		t.Fatalf("moving the start onto the end: %v", err)
	}
	if end := f.storedEnd(t, omnibus); end != nil {
		t.Errorf("a start moved onto the end left the end at %v, want none", *end)
	}

	if err := f.repo.UpsertBook(f.ctx, f.seriesID, omnibus, 1, SpanEnd{Set: true, Value: ptr(3)}, nil); err != nil {
		t.Fatalf("setting the end: %v", err)
	}
	if err := f.repo.UpsertBook(f.ctx, f.seriesID, omnibus, 1, SpanEnd{Set: true}, nil); err != nil {
		t.Fatalf("clearing the end: %v", err)
	}
	if end := f.storedEnd(t, omnibus); end != nil {
		t.Errorf("clearing the end left %v", *end)
	}

	// And the table itself refuses an end that does not come after the start,
	// whatever writes to it.
	if _, err := f.pool.Exec(f.ctx,
		`UPDATE book_series SET position_end = 1 WHERE book_id = $1 AND series_id = $2`,
		omnibus, f.seriesID); err == nil {
		t.Error("the table took a span from 1 to 1")
	}
}

// Promotion does not turn a volume an omnibus prints into a placeholder.
//
// Otherwise the spanned volumes come straight back as missing books the next
// time the run is promoted, which is the bug again by a different road.
func TestPromotionLeavesSpannedVolumesAlone(t *testing.T) {
	f := newSpanFixture(t, "ZZ promotion span series", 4)
	f.hold(t, "ZZ promotion span Vols. 1-3.5", 1, ptr(3.5))
	// This second span is not owned; it must not suppress inference of vol 5.
	unheld := f.hold(t, "ZZ unheld span Vols. 4-5", 4, ptr(5))
	if _, err := f.pool.Exec(f.ctx, `DELETE FROM copies WHERE book_id = $1`, unheld); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(f.ctx, `UPDATE series SET total_count = 5 WHERE id = $1`, f.seriesID); err != nil {
		t.Fatal(err)
	}
	if got := f.bookCount(t); got != 4 {
		t.Fatalf("held span should cover 1, 2, 3 and 3.5; got %d slots", got)
	}

	// Volume two is one a provider listed; three is only implied by the total.
	if _, err := f.pool.Exec(f.ctx,
		`INSERT INTO series_volumes (id, series_id, position, title) VALUES ($1, $4, 2, 'ZZ provider vol 2'), ($2, $4, 2.5, 'ZZ side story'), ($3, $4, 3.5, 'ZZ fractional endpoint')`,
		uuid.New(), uuid.New(), uuid.New(), f.seriesID); err != nil {
		t.Fatalf("recording volume two: %v", err)
	}

	got, err := f.repo.PromoteVolumes(f.ctx, f.seriesID)
	if err != nil {
		t.Fatalf("promoting: %v", err)
	}
	// The side story is a gap despite sitting inside the range. Five is a gap
	// because the second omnibus is unheld.
	if got.Matched != 0 || got.Promoted != 2 {
		t.Errorf("promotion reported %+v, want 0 matched and 2 promoted", got)
	}

	// The provider's volume two stays on record, unpromoted: the provider saw
	// it, and dropping the span later should let it promote then.
	var vol2Promoted bool
	if err := f.pool.QueryRow(f.ctx,
		`SELECT book_id IS NOT NULL FROM series_volumes WHERE series_id = $1 AND position = 2`,
		f.seriesID).Scan(&vol2Promoted); err != nil {
		t.Fatalf("reading volume two: %v", err)
	}
	if vol2Promoted {
		t.Error("volume two was promoted inside the omnibus' span")
	}

	var placeholders []float64
	rows, err := f.pool.Query(f.ctx, `
		SELECT bs.position FROM book_series bs
		  LEFT JOIN copies c ON c.book_id = bs.book_id
		 WHERE bs.series_id = $1 AND c.id IS NULL
		 ORDER BY bs.position`, f.seriesID)
	if err != nil {
		t.Fatalf("listing placeholders: %v", err)
	}
	for rows.Next() {
		var p float64
		if err := rows.Scan(&p); err != nil {
			t.Fatal(err)
		}
		placeholders = append(placeholders, p)
	}
	rows.Close()
	if len(placeholders) != 3 || placeholders[0] != 2.5 || placeholders[1] != 4 || placeholders[2] != 5 {
		t.Errorf("promotion made placeholders at %v, want 2.5, the unheld span at 4, and the inferred 5", placeholders)
	}

	var inferred int
	if err := f.pool.QueryRow(f.ctx,
		`SELECT count(*) FROM series_volumes WHERE series_id = $1 AND position = 3`,
		f.seriesID).Scan(&inferred); err != nil {
		t.Fatalf("counting inferred volumes: %v", err)
	}
	if inferred != 0 {
		t.Errorf("the total inferred a volume three inside the omnibus")
	}
}
