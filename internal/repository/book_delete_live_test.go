// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725

package repository

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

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
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connecting: %v", err)
	}
	defer pool.Close()

	var mediaTypeID, libraryID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM media_types ORDER BY name LIMIT 1`).Scan(&mediaTypeID); err != nil {
		t.Fatalf("no media types: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM libraries ORDER BY created_at LIMIT 1`).Scan(&libraryID); err != nil {
		t.Fatalf("no libraries: %v", err)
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
	// a loan on that copy. Media tests add their own attachment.
	fixture := func(t *testing.T) (bookID, copyID, editionID uuid.UUID) {
		t.Helper()
		bookID, copyID = uuid.New(), uuid.New()
		editionID = uuid.New()
		title := "delete fixture " + bookID.String()
		exec(t, `INSERT INTO books (id, title, media_type_id, sort_title, title_key) VALUES ($1, $2, $3, $4, $5)`,
			bookID, title, mediaTypeID, title, title)
		t.Cleanup(func() {
			_, _ = pool.Exec(ctx, `DELETE FROM copies WHERE book_id = $1`, bookID)
			_, _ = pool.Exec(ctx, `DELETE FROM cover_images WHERE entity_id = $1 OR entity_id = $2`, bookID, editionID)
			_, _ = pool.Exec(ctx, `DELETE FROM books WHERE id = $1`, bookID)
		})
		exec(t, `INSERT INTO book_editions (id, book_id, format, is_primary) VALUES ($1, $2, 'paperback', true)`, editionID, bookID)
		exec(t, `INSERT INTO copies (id, library_id, book_id, edition_id) VALUES ($1, $2, $3, $4)`, copyID, libraryID, bookID, editionID)
		exec(t, `INSERT INTO loans (library_id, book_id, copy_id, loaned_to) VALUES ($1, $2, $3, 'a friend')`, libraryID, bookID, copyID)
		return bookID, copyID, editionID
	}

	t.Run("book removed from its library is purged", func(t *testing.T) {
		bookID, copyID, _ := fixture(t)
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
		if n := count(t, `SELECT count(*) FROM book_editions WHERE book_id = $1`, bookID); n != 0 {
			t.Errorf("%d editions left behind", n)
		}
	})

	t.Run("book a library still holds is refused", func(t *testing.T) {
		bookID, copyID, _ := fixture(t)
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

	const (
		bookCover = `INSERT INTO cover_images (id, entity_type, entity_id, filename, mime_type)
		             VALUES ($1, 'book', $2, 'shared.jpg', 'image/jpeg')`
		editionCover = `INSERT INTO cover_images (id, entity_type, entity_id, filename, mime_type)
		                VALUES ($1, 'edition', $2, 'cover.jpg', 'image/jpeg')`
		linkedCover = `INSERT INTO cover_images (id, entity_type, entity_id, filename, mime_type, edition_id)
		               VALUES ($1, 'book', $2, 'shared.jpg', 'image/jpeg', $3)`
		photo = `INSERT INTO copy_photos (id, copy_id, filename) VALUES ($1, $2, 'front.jpg')`
		file  = `INSERT INTO edition_files (id, edition_id, file_format, file_path)
		        VALUES ($1, $2, $3, 'fixture/shared-media')`
	)
	for _, kind := range []string{"book cover", "edition cover", "shared edition-linked cover", "copy photo", "epub", "m4b", "pdf"} {
		t.Run("refuses "+kind, func(t *testing.T) {
			bookID, copyID, editionID := fixture(t)
			exec(t, `UPDATE copies SET deleted_at = NOW() WHERE id = $1`, copyID)
			attachmentID := uuid.New()
			table := "cover_images"
			switch kind {
			case "book cover":
				exec(t, bookCover, attachmentID, bookID)
			case "edition cover":
				exec(t, editionCover, attachmentID, editionID)
			case "shared edition-linked cover":
				otherBook, _, _ := fixture(t)
				exec(t, linkedCover, attachmentID, otherBook, editionID)
				if err := books.Delete(ctx, otherBook); !errors.Is(err, ErrInUse) {
					t.Fatalf("live holding should take precedence: %v", err)
				}
			case "copy photo":
				table = "copy_photos"
				exec(t, photo, attachmentID, copyID)
			default:
				table = "edition_files"
				exec(t, file, attachmentID, editionID, kind)
			}

			if err := books.Delete(ctx, bookID); !errors.Is(err, ErrBookHasStoredMedia) {
				t.Fatalf("want stored media conflict, got %v", err)
			}
			for _, check := range []struct {
				table string
				id    uuid.UUID
			}{
				{"books", bookID}, {"copies", copyID}, {"book_editions", editionID}, {table, attachmentID},
			} {
				if n := count(t, `SELECT count(*) FROM `+check.table+` WHERE id = $1`, check.id); n != 1 {
					t.Errorf("%s row was not preserved", check.table)
				}
			}
			if n := count(t, `SELECT count(*) FROM loans WHERE copy_id = $1`, copyID); n != 1 {
				t.Error("loan was not preserved")
			}
		})
	}

	for _, kind := range []string{"cover", "edition file", "photo", "restored copy"} {
		t.Run("sees concurrent "+kind, func(t *testing.T) {
			bookID, copyID, editionID := fixture(t)
			exec(t, `UPDATE copies SET deleted_at = NOW() WHERE id = $1`, copyID)
			writer, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = writer.Rollback(ctx) }()
			var pid int
			if err := writer.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
				t.Fatal(err)
			}
			want := ErrBookHasStoredMedia
			switch kind {
			case "cover":
				_, err = writer.Exec(ctx, bookCover, uuid.New(), bookID)
			case "edition file":
				_, err = writer.Exec(ctx, file, uuid.New(), editionID, "m4b")
			case "photo":
				_, err = writer.Exec(ctx, photo, uuid.New(), copyID)
			case "restored copy":
				_, err = writer.Exec(ctx, `UPDATE copies SET deleted_at = NULL WHERE id = $1`, copyID)
				want = ErrInUse
			}
			if err != nil {
				t.Fatal(err)
			}

			done := make(chan error, 1)
			go func() { done <- books.Delete(ctx, bookID) }()
			// Verify the purge reached the lock wait before allowing the writer
			// to commit. This tests a fresh media snapshot after the lock wait.
			deadline := time.NewTimer(5 * time.Second)
			defer deadline.Stop()
			tick := time.NewTicker(10 * time.Millisecond)
			defer tick.Stop()
			waiting := false
			for !waiting {
				select {
				case err := <-done:
					t.Fatalf("purge did not wait for attachment: %v", err)
				case <-deadline.C:
					t.Fatal("purge never waited for attachment")
				case <-tick.C:
					err := writer.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
					                           WHERE $1 = ANY(pg_blocking_pids(pid)))`, pid).Scan(&waiting)
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := writer.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if err := <-done; !errors.Is(err, want) {
				t.Fatalf("want %v after lock wait, got %v", want, err)
			}
		})
	}

	t.Run("cover cannot attach after purge", func(t *testing.T) {
		bookID, copyID, editionID := fixture(t)
		exec(t, `UPDATE copies SET deleted_at = NOW() WHERE id = $1`, copyID)
		if err := books.Delete(ctx, bookID); err != nil {
			t.Fatal(err)
		}
		for query, target := range map[string]uuid.UUID{bookCover: bookID, editionCover: editionID} {
			_, err := pool.Exec(ctx, query, uuid.New(), target)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "23503" {
				t.Fatalf("want missing cover target, got %v", err)
			}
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
