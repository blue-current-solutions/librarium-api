// SPDX-License-Identifier: AGPL-3.0-only

package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/fireball1725/librarium-api/internal/repository"
	"github.com/fireball1725/librarium-api/internal/service"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestAdminDeleteBookSafe(t *testing.T) {
	dsn := os.Getenv("LIBRARIUM_TEST_DSN")
	if dsn == "" {
		t.Skip("set LIBRARIUM_TEST_DSN to run")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	var mediaType, owner, library uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM media_types ORDER BY name LIMIT 1`).Scan(&mediaType); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT id, owner_id FROM libraries ORDER BY created_at LIMIT 1`).Scan(&library, &owner); err != nil {
		t.Fatal(err)
	}
	covered, clean := uuid.New(), uuid.New()
	fixtureIDs := []uuid.UUID{covered, clean}
	defer func() {
		for _, q := range []string{`DELETE FROM copies WHERE book_id = ANY($1)`, `DELETE FROM cover_images WHERE entity_type = 'book' AND entity_id = ANY($1)`, `DELETE FROM books WHERE id = ANY($1)`} {
			if _, err := pool.Exec(ctx, q, fixtureIDs); err != nil {
				t.Errorf("cleaning test fixtures: %v", err)
			}
		}
	}()
	for _, id := range fixtureIDs {
		if _, err := pool.Exec(ctx, `INSERT INTO books (id, title, sort_title, title_key, media_type_id) VALUES ($1, $2::text, $2::text, $2::text, $3)`, id, "admin delete fixture "+id.String(), mediaType); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO copies (library_id, book_id) VALUES ($1, $2)`, library, covered); err != nil {
		t.Fatal(err)
	}
	books := repository.NewBookRepo(pool)
	svc := service.NewBookService(pool, books, nil, nil, nil, nil, nil, repository.NewCoverRepo(pool), nil, t.TempDir())
	handler := &BookHandler{svc: svc}
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /admin/books/{book_id}", handler.AdminDeleteBook)
	call := func(id uuid.UUID, status int, message string) {
		t.Helper()
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, httptest.NewRequest(http.MethodDelete, "/admin/books/"+id.String(), nil))
		if res.Code != status {
			t.Fatalf("want HTTP %d, got %d: %s", status, res.Code, res.Body)
		}
		if message == "" {
			return
		}
		var body struct{ Error string }
		if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || !strings.Contains(body.Error, message) {
			t.Fatalf("want error containing %q, got %s (%v)", message, res.Body, err)
		}
	}
	const coverBytes = "stored cover fixture"
	if err := svc.StoreCoverFromUpload(ctx, covered, owner, []byte(coverBytes), "image/jpeg"); err != nil {
		t.Fatal(err)
	}
	file, _, err := svc.GetBookCoverPath(ctx, covered)
	if err != nil {
		t.Fatal(err)
	}
	call(covered, http.StatusConflict, "still held by a library")
	if _, err := pool.Exec(ctx, `UPDATE copies SET deleted_at = NOW() WHERE book_id = $1`, covered); err != nil {
		t.Fatal(err)
	}
	call(covered, http.StatusConflict, "attached stored media")
	call(clean, http.StatusNoContent, "")
	call(clean, http.StatusNotFound, "book not found")
	if b, err := os.ReadFile(file); err != nil || string(b) != coverBytes {
		t.Fatalf("stored file changed: %q, %v", b, err)
	}
	if current, _, err := svc.GetBookCoverPath(ctx, covered); err != nil || current != file {
		t.Fatalf("cover reference changed: %q, %v", current, err)
	}
	if err := svc.StoreCoverFromUpload(ctx, clean, owner, []byte(coverBytes), "image/jpeg"); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("cover upload after purge: %v", err)
	}
}
