// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725

package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/fireball1725/librarium-api/internal/models"
	"github.com/fireball1725/librarium-api/internal/repository"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Add Book files the new copy on the shelf in the destination bar, and hands
// over authors by name so it needn't search and create each one itself.
//
// Skipped unless LIBRARIUM_TEST_DSN is set. Makes its own library, places,
// book and contributors, and removes them.
func TestCreateBookFilesTheCopyAndResolvesNames(t *testing.T) {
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
	var user, mediaType uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM media_types ORDER BY name LIMIT 1`).Scan(&mediaType); err != nil {
		t.Skipf("no media types: %v", err)
	}
	user = uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, username, display_name, email) VALUES ($1, $2, $3, $4)`,
		user, "addbooks-"+run, "addbooks fixture", run+"@example.test"); err != nil {
		t.Fatal(err)
	}
	lib, other := uuid.New(), uuid.New()
	for _, l := range []uuid.UUID{lib, other} {
		if _, err := pool.Exec(ctx, `INSERT INTO libraries (id, name, slug, owner_id) VALUES ($1, $2, $3, $4)`,
			l, "addbooks fixture "+l.String(), "addbooks-"+l.String(), user); err != nil {
			t.Fatal(err)
		}
	}
	author := "Addbooks Author " + run
	existing := "Addbooks Existing " + run
	stranger := "Addbooks Stranger " + run
	var bookID uuid.UUID
	t.Cleanup(func() {
		for _, step := range []struct {
			q    string
			args []any
		}{
			{`DELETE FROM copies WHERE library_id = ANY($1)`, []any{[]uuid.UUID{lib, other}}},
			{`DELETE FROM books WHERE id = $1`, []any{bookID}},
			{`DELETE FROM contributors WHERE name = ANY($1)`, []any{[]string{author, existing, stranger}}},
			{`DELETE FROM copy_locations WHERE library_id = ANY($1)`, []any{[]uuid.UUID{lib, other}}},
			{`DELETE FROM libraries WHERE id = ANY($1)`, []any{[]uuid.UUID{lib, other}}},
			{`DELETE FROM users WHERE id = $1`, []any{user}},
		} {
			if _, err := pool.Exec(ctx, step.q, step.args...); err != nil {
				t.Logf("cleanup: %v", err)
			}
		}
	})

	locations := repository.NewCopyLocationRepo(pool)
	shelf, err := locations.Create(ctx, lib, "Shelf 3", nil)
	if err != nil {
		t.Fatal(err)
	}
	elsewhere, err := locations.Create(ctx, other, "Somewhere else", nil)
	if err != nil {
		t.Fatal(err)
	}
	contributors := repository.NewContributorRepo(pool)
	pre, err := contributors.Create(ctx, uuid.New(), existing, DeriveSortName(existing), false)
	if err != nil {
		t.Fatal(err)
	}

	svc := NewBookService(pool, repository.NewBookRepo(pool), repository.NewLibraryBookRepo(pool), contributors,
		repository.NewEditionRepo(pool), repository.NewTagRepo(pool), repository.NewGenreRepo(pool),
		repository.NewCoverRepo(pool), repository.NewAISuggestionsRepo(pool), "")
	svc.SetLocationRepo(locations)

	isbn := isbn13("9798" + fmt.Sprintf("%08d", uuid.New().ID()%100000000))
	req := BookRequest{
		Title: "Addbooks fixture " + run, MediaTypeID: mediaType,
		NamedContributors: []NamedContributor{{Name: author}, {Name: existing, Role: "illustrator"}, {Name: author}},
		Edition:           &EditionRequest{Format: "paperback", ISBN13: isbn, IsPrimary: true},
		LocationID:        &shelf.ID,
	}
	res, err := svc.CreateBook(ctx, lib, user, req)
	if err != nil {
		t.Fatal(err)
	}
	book := res.Book
	bookID = book.ID
	if res.MatchedExisting || res.AlreadyInLibrary || res.IgnoredFields == nil || len(res.IgnoredFields) != 0 {
		t.Errorf("new book: matched %v, already held %v, ignored %#v; want false, false, []", res.MatchedExisting, res.AlreadyInLibrary, res.IgnoredFields)
	}

	var filed int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM copies WHERE book_id = $1 AND library_id = $2 AND location_id = $3 AND deleted_at IS NULL`,
		book.ID, lib, shelf.ID).Scan(&filed); err != nil || filed != 1 {
		t.Errorf("new book: %d copies on the shelf (%v), want 1", filed, err)
	}
	var names []string
	var reusedPre bool
	rows, _ := pool.Query(ctx, `SELECT c.name, c.id = $2 FROM book_contributors bc JOIN contributors c ON c.id = bc.contributor_id WHERE bc.book_id = $1 ORDER BY bc.display_order`, book.ID, pre.ID)
	for rows.Next() {
		var n string
		var isPre bool
		_ = rows.Scan(&n, &isPre)
		names = append(names, n)
		reusedPre = reusedPre || isPre
	}
	rows.Close()
	if len(names) != 2 || names[0] != author || !reusedPre {
		t.Errorf("contributors = %v (existing reused: %v), want the new author then the existing person, once each", names, reusedPre)
	}

	t.Run("identifier comparison failure does not commit the first holding", func(t *testing.T) {
		t.Cleanup(func() {
			if _, err := pool.Exec(ctx, `DELETE FROM copies WHERE library_id = $1 AND book_id = $2`, other, book.ID); err != nil {
				t.Errorf("cleaning up retry fixture: %v", err)
			}
		})
		// ISBN matches before identifiers are looked at. PostgreSQL rejects a
		// NUL when the comparison sends it as text, after the copy write.
		invalid := req
		invalid.LocationID = &elsewhere.ID
		edition := *req.Edition
		edition.Identifiers = []models.EditionIdentifierInput{{Scheme: "upc", Value: "bad\x00value"}}
		invalid.Edition = &edition
		if _, err := svc.CreateBook(ctx, other, user, invalid); err == nil || !strings.Contains(err.Error(), "comparing identifiers") {
			t.Fatalf("expected a comparison error, got %v", err)
		}
		var count int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM copies WHERE library_id = $1 AND book_id = $2`, other, book.ID).Scan(&count); err != nil || count != 0 {
			t.Errorf("after comparison failure: got %d copy rows (%v), want none", count, err)
		}
		edition.Identifiers = []models.EditionIdentifierInput{{Scheme: "provider-probe", Value: uuid.NewString()}}
		retry, err := svc.CreateBook(ctx, other, user, invalid)
		if err != nil {
			t.Fatal(err)
		}
		if retry.Book.ID != book.ID || !retry.MatchedExisting || retry.AlreadyInLibrary || strings.Join(retry.IgnoredFields, ",") != "edition.identifiers" {
			t.Errorf("retry should return a first holding and report the unapplied identifier: %+v", retry)
		}
		var filed int
		if err := pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE location_id = $3 AND edition_id IS NOT NULL)
			FROM copies WHERE library_id = $1 AND book_id = $2`, other, book.ID, elsewhere.ID).Scan(&count, &filed); err != nil || count != 1 || filed != 1 {
			t.Errorf("retry: got %d rows, %d edition copies on shelf (%v), want 1 and 1", count, filed, err)
		}
	})

	t.Run("concurrent successful adds record one copy per request and one first holding", func(t *testing.T) {
		t.Cleanup(func() {
			if _, err := pool.Exec(ctx, `DELETE FROM copies WHERE library_id = $1 AND book_id = $2`, other, book.ID); err != nil {
				t.Errorf("cleaning up concurrent fixture: %v", err)
			}
		})
		match := req
		match.LocationID = &elsewhere.ID
		type outcome struct {
			result *CreateBookResult
			err    error
		}
		start, done := make(chan struct{}), make(chan outcome, 2)
		for range 2 {
			go func() {
				<-start
				result, err := svc.CreateBook(ctx, other, user, match)
				done <- outcome{result, err}
			}()
		}
		close(start)
		first := 0
		for range 2 {
			out := <-done
			if out.err != nil {
				t.Errorf("concurrent match: %v", out.err)
				continue
			}
			if !out.result.AlreadyInLibrary {
				first++
			}
			if !out.result.MatchedExisting || out.result.AdoptedEditionlessCopy {
				t.Errorf("concurrent match did not insert a copy: %+v", out.result)
			}
		}
		var count, filed int
		if err := pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE location_id = $3 AND edition_id IS NOT NULL)
			FROM copies WHERE library_id = $1 AND book_id = $2`, other, book.ID, elsewhere.ID).Scan(&count, &filed); err != nil || first != 1 || count != 2 || filed != 2 {
			t.Errorf("concurrent adds: got %d first holds, %d rows, %d edition copies on shelf (%v), want 1, 2, 2", first, count, filed, err)
		}
	})

	// The same ISBN again is a second copy of that edition, filed too, and
	// says it found the book this library already holds. Nothing differs, so
	// nothing is reported as ignored.
	again, err := svc.CreateBook(ctx, lib, user, req)
	if err != nil {
		t.Fatal(err)
	}
	if again.Book.ID != book.ID || !again.MatchedExisting || !again.AlreadyInLibrary || len(again.IgnoredFields) != 0 {
		t.Errorf("rescan: book %v matched %v, already held %v, ignored %v; want %v, true, true, none",
			again.Book.ID, again.MatchedExisting, again.AlreadyInLibrary, again.IgnoredFields, book.ID)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM copies WHERE book_id = $1 AND library_id = $2 AND location_id = $3 AND deleted_at IS NULL`,
		book.ID, lib, shelf.ID).Scan(&filed); err != nil || filed != 2 {
		t.Errorf("second copy: %d copies on the shelf (%v), want 2", filed, err)
	}

	// A different title and an author the book doesn't have are not written
	// to the shared record, and are reported instead. The unknown author is
	// not created either.
	changed := req
	changed.LocationID = nil
	changed.Title = "Changed Title " + run
	changed.NamedContributors = []NamedContributor{{Name: stranger}}
	third, err := svc.CreateBook(ctx, lib, user, changed)
	if err != nil {
		t.Fatal(err)
	}
	if third.Book.Title != book.Title || !third.MatchedExisting || !third.AlreadyInLibrary {
		t.Errorf("changed title: %q matched %v already held %v; want the stored %q, true, true",
			third.Book.Title, third.MatchedExisting, third.AlreadyInLibrary, book.Title)
	}
	if got := strings.Join(third.IgnoredFields, ","); got != "title,contributors" {
		t.Errorf("changed title: ignored %q, want title,contributors", got)
	}
	var strangers int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM contributors WHERE name = $1`, stranger).Scan(&strangers); err != nil || strangers != 0 {
		t.Errorf("unapplied contributor: %d rows (%v), want none created", strangers, err)
	}

	// A book no library holds any more is still the same printing: it is
	// reattached, and the response says this library did not hold it.
	if err := svc.RemoveBookFromLibrary(ctx, lib, book.ID); err != nil {
		t.Fatal(err)
	}
	changed.Title = "Brand New Title " + run
	changed.NamedContributors = nil
	back, err := svc.CreateBook(ctx, lib, user, changed)
	if err != nil {
		t.Fatal(err)
	}
	if back.Book.ID != book.ID || !back.MatchedExisting || back.AlreadyInLibrary || strings.Join(back.IgnoredFields, ",") != "title" {
		t.Errorf("detached: book %v matched %v already held %v ignored %v; want %v, true, false, [title]",
			back.Book.ID, back.MatchedExisting, back.AlreadyInLibrary, back.IgnoredFields, book.ID)
	}

	t.Run("existing editionless copy keeps its identity and is filed itself", func(t *testing.T) {
		place, err := locations.Create(ctx, lib, "Another shelf", nil)
		if err != nil {
			t.Fatal(err)
		}
		var otherCopy uuid.UUID
		if err := pool.QueryRow(ctx, `UPDATE copies SET location_id = $3
			WHERE library_id = $1 AND book_id = $2 AND deleted_at IS NULL RETURNING id`, lib, book.ID, shelf.ID).Scan(&otherCopy); err != nil {
			t.Fatal(err)
		}
		var adoptedID uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO copies (library_id, book_id, notes, location_id, created_at)
			VALUES ($1, $2, 'keep this note', $3, NOW() - interval '1 day') RETURNING id`, lib, book.ID, shelf.ID).Scan(&adoptedID); err != nil {
			t.Fatal(err)
		}
		match := req
		match.LocationID = &place.ID
		edition := *req.Edition
		edition.Identifiers = []models.EditionIdentifierInput{{Scheme: "upc", Value: "bad\x00value"}}
		match.Edition = &edition
		if _, err := svc.CreateBook(ctx, lib, user, match); err == nil || !strings.Contains(err.Error(), "comparing identifiers") {
			t.Fatalf("expected a comparison error, got %v", err)
		}
		var unchanged bool
		if err := pool.QueryRow(ctx, `SELECT edition_id IS NULL AND location_id = $2 AND notes = 'keep this note'
			FROM copies WHERE id = $1`, adoptedID, shelf.ID).Scan(&unchanged); err != nil || !unchanged {
			t.Errorf("failed match mutated the editionless copy (%v)", err)
		}

		match.Edition = req.Edition
		result, err := svc.CreateBook(ctx, lib, user, match)
		if err != nil {
			t.Fatal(err)
		}
		if !result.MatchedExisting || !result.AlreadyInLibrary || !result.AdoptedEditionlessCopy {
			t.Errorf("expected an edition assignment, not a new copy: %+v", result)
		}
		var count, correctlyFiled int
		if err := pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE edition_id IS NOT NULL AND
			((id = $3 AND location_id = $4 AND notes = 'keep this note') OR (id = $5 AND location_id = $6)))
			FROM copies WHERE library_id = $1 AND book_id = $2 AND deleted_at IS NULL`,
			lib, book.ID, adoptedID, place.ID, otherCopy, shelf.ID).Scan(&count, &correctlyFiled); err != nil || count != 2 || correctlyFiled != 2 {
			t.Errorf("adoption: got %d active copies, %d correctly filed (%v), want 2 and 2", count, correctlyFiled, err)
		}
	})

	// A place in another library is refused before anything is written.
	req.LocationID = &elsewhere.ID
	if _, err := svc.CreateBook(ctx, lib, user, req); !errors.Is(err, ErrLocationElsewhere) {
		t.Errorf("place in another library: %v, want ErrLocationElsewhere", err)
	}
}

// isbn13 adds the check digit to twelve digits.
func isbn13(body string) string {
	sum := 0
	for i, c := range body {
		d := int(c - '0')
		if i%2 == 1 {
			d *= 3
		}
		sum += d
	}
	return body + fmt.Sprint((10-sum%10)%10)
}
