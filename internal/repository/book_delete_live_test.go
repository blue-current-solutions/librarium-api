// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725

package repository

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// An admin purge of a book that had been removed from its library used to fail
// with a 500: removing it only soft-deletes the copies, and copies.book_id is
// ON DELETE RESTRICT, so the bare DELETE FROM books tripped the foreign key and
// removed nothing.
//
// Skipped unless LIBRARIUM_TEST_DSN is set. BookRepo.Delete runs its own
// transaction, so each case commits and cleans up after itself.
func TestBookDelete(t *testing.T) {
	dsn := os.Getenv("LIBRARIUM_TEST_DSN")
	if dsn == "" {
		t.Skip("set LIBRARIUM_TEST_DSN to run")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connecting: %v", err)
	}
	defer pool.Close()

	var mediaTypeID, libraryID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM media_types ORDER BY name LIMIT 1`).Scan(&mediaTypeID); err != nil {
		t.Skipf("no media types: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM libraries ORDER BY created_at LIMIT 1`).Scan(&libraryID); err != nil {
		t.Skipf("no libraries: %v", err)
	}

	books := &BookRepo{db: pool}
	libraryBooks := &LibraryBookRepo{db: pool}

	exec := func(t *testing.T, sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	count := func(t *testing.T, sql string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return n
	}
	// fixture makes a book with one edition and one copy in the library, with
	// a loan and a photo on that copy, so the purge has every dependant of a
	// copy to get through.
	fixture := func(t *testing.T) (bookID, copyID uuid.UUID) {
		t.Helper()
		bookID, copyID = uuid.New(), uuid.New()
		editionID := uuid.New()
		title := "delete fixture " + bookID.String()
		exec(t, `INSERT INTO books (id, title, media_type_id, sort_title, title_key) VALUES ($1, $2, $3, $4, $5)`,
			bookID, title, mediaTypeID, title, title)
		t.Cleanup(func() {
			_, _ = pool.Exec(ctx, `DELETE FROM copies WHERE book_id = $1`, bookID)
			_, _ = pool.Exec(ctx, `DELETE FROM books WHERE id = $1`, bookID)
		})
		exec(t, `INSERT INTO book_editions (id, book_id, format, is_primary) VALUES ($1, $2, 'paperback', true)`, editionID, bookID)
		exec(t, `INSERT INTO copies (id, library_id, book_id, edition_id) VALUES ($1, $2, $3, $4)`, copyID, libraryID, bookID, editionID)
		exec(t, `INSERT INTO loans (library_id, book_id, copy_id, loaned_to) VALUES ($1, $2, $3, 'a friend')`, libraryID, bookID, copyID)
		exec(t, `INSERT INTO copy_photos (copy_id, filename) VALUES ($1, 'front.jpg')`, copyID)
		return bookID, copyID
	}

	t.Run("book removed from its library is purged", func(t *testing.T) {
		bookID, copyID := fixture(t)
		if err := libraryBooks.RemoveBookFromLibrary(ctx, libraryID, bookID); err != nil {
			t.Fatalf("removing from library: %v", err)
		}
		if err := books.Delete(ctx, bookID); err != nil {
			t.Fatalf("delete: %v", err)
		}
		if n := count(t, `SELECT count(*) FROM books WHERE id = $1`, bookID); n != 0 {
			t.Errorf("book still there")
		}
		if n := count(t, `SELECT count(*) FROM copies WHERE book_id = $1`, bookID); n != 0 {
			t.Errorf("%d removed copies left behind", n)
		}
		if n := count(t, `SELECT count(*) FROM loans WHERE copy_id = $1 OR book_id = $2`, copyID, bookID); n != 0 {
			t.Errorf("%d loans left behind", n)
		}
		if n := count(t, `SELECT count(*) FROM copy_photos WHERE copy_id = $1`, copyID); n != 0 {
			t.Errorf("%d copy photos left behind", n)
		}
		if n := count(t, `SELECT count(*) FROM book_editions WHERE book_id = $1`, bookID); n != 0 {
			t.Errorf("%d editions left behind", n)
		}
	})

	t.Run("book a library still holds is refused", func(t *testing.T) {
		bookID, copyID := fixture(t)
		// A second, already-removed copy must survive the refusal too: the
		// whole purge is one transaction.
		removedID := uuid.New()
		exec(t, `INSERT INTO copies (id, library_id, book_id, deleted_at) VALUES ($1, $2, $3, NOW())`, removedID, libraryID, bookID)

		if err := books.Delete(ctx, bookID); !errors.Is(err, ErrInUse) {
			t.Fatalf("want ErrInUse, got %v", err)
		}
		if n := count(t, `SELECT count(*) FROM books WHERE id = $1`, bookID); n != 1 {
			t.Errorf("book was deleted")
		}
		if n := count(t, `SELECT count(*) FROM copies WHERE id IN ($1, $2)`, copyID, removedID); n != 2 {
			t.Errorf("want both copies kept, got %d", n)
		}
	})

	t.Run("book with no copies is deleted", func(t *testing.T) {
		bookID := uuid.New()
		title := "delete fixture " + bookID.String()
		exec(t, `INSERT INTO books (id, title, media_type_id, sort_title, title_key) VALUES ($1, $2, $3, $4, $5)`,
			bookID, title, mediaTypeID, title, title)
		t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM books WHERE id = $1`, bookID) })
		if err := books.Delete(ctx, bookID); err != nil {
			t.Fatalf("delete: %v", err)
		}
		if n := count(t, `SELECT count(*) FROM books WHERE id = $1`, bookID); n != 0 {
			t.Errorf("book still there")
		}
	})

	t.Run("missing book is not found", func(t *testing.T) {
		if err := books.Delete(ctx, uuid.New()); !errors.Is(err, ErrNotFound) {
			t.Fatalf("want ErrNotFound, got %v", err)
		}
	})
}
