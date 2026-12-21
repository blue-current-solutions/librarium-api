// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725 (Adaléa)

package handlers

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/fireball1725/librarium-api/internal/models"
	"github.com/fireball1725/librarium-api/internal/service"
	"github.com/google/uuid"
)

// A create that matched an existing edition made no book, so it is not a 201,
// and the body says what it matched and what it left out.
func TestCreateBookBodySaysWhetherItMatched(t *testing.T) {
	book := &models.Book{ID: uuid.New(), Title: "Original Title"}

	status, body := createBookBody(&service.CreateBookResult{Book: book})
	if status != http.StatusCreated {
		t.Errorf("new book: status %d, want 201", status)
	}
	if body["matched_existing"] != false || body["already_in_library"] != false || body["adopted_editionless_copy"] != false {
		t.Errorf("new book: matched/already/adopted flags should all be false: %v", body)
	}
	// nil must still marshal as [] for the clients.
	if raw, _ := json.Marshal(body["ignored_fields"]); string(raw) != "[]" {
		t.Errorf("new book: ignored_fields %s, want []", raw)
	}

	status, body = createBookBody(&service.CreateBookResult{
		Book: book, MatchedExisting: true, AlreadyInLibrary: true, AdoptedEditionlessCopy: true, IgnoredFields: []string{"title"},
	})
	if status != http.StatusOK {
		t.Errorf("matched: status %d, want 200", status)
	}
	if body["id"] != book.ID || body["title"] != "Original Title" {
		t.Errorf("matched: body is not the existing book: %v", body)
	}
	if body["matched_existing"] != true || body["already_in_library"] != true || body["adopted_editionless_copy"] != true {
		t.Errorf("adopted copy: matched/already/adopted flags should all be true: %v", body)
	}
	if raw, _ := json.Marshal(body["ignored_fields"]); string(raw) != `["title"]` {
		t.Errorf("matched: ignored_fields %s, want [\"title\"]", raw)
	}
}
