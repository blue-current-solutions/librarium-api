// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725 (Adaléa)

package service

import (
	"strings"

	"github.com/fireball1725/librarium-api/internal/models"
	"github.com/google/uuid"
)

// CreateBookResult is what CreateBook did, not only the book it ended on.
//
// A create whose ISBN or identifier matches an edition already in the database
// records a copy of that edition rather than a second record of the same printing.
// That used to look exactly like a create, so a client that sent a new title
// was told "201, here is your book" and handed back the old title. These fields
// say what happened instead.
type CreateBookResult struct {
	Book *models.Book
	// MatchedExisting is true when the request's ISBN or identifier matched an
	// edition that already existed, and the book returned is that edition's
	// work rather than a new one.
	MatchedExisting bool
	// AlreadyInLibrary is true when the library held the matched work before
	// this request.
	// Always false when MatchedExisting is false.
	AlreadyInLibrary bool
	// AdoptedEditionlessCopy is true when a match assigned the edition to an
	// existing copy rather than inserting a new one.
	AdoptedEditionlessCopy bool
	// IgnoredFields names each field the request supplied that the existing
	// record does not hold, using the request's JSON names (edition fields as
	// "edition.<name>"). Nothing is written to the existing work or edition:
	// they may be shared with other libraries, and a scan is not the place to
	// rename someone else's book. A client that wants the change makes it with
	// the update endpoints. Empty, never nil.
	IgnoredFields []string
}

// unappliedFields lists the request fields a reused book and edition do not
// already hold. A field left empty in the request is not listed, and nor is one
// whose value matches what is stored: a rescan of the same book reports nothing.
//
// Lists (contributors, tags, genres, identifiers) are listed when the request
// names any entry the existing record lacks. idHeld answers whether the matched
// edition already carries an identifier, so this stays free of the database.
func unappliedFields(req BookRequest, book *models.Book, edition *models.BookEdition, idHeld func(models.EditionIdentifierInput) bool) []string {
	out := make([]string, 0)
	differs := func(name, supplied, stored string) {
		if s := strings.TrimSpace(supplied); s != "" && s != strings.TrimSpace(stored) {
			out = append(out, name)
		}
	}

	differs("title", req.Title, book.Title)
	differs("subtitle", req.Subtitle, book.Subtitle)
	differs("description", req.Description, book.Description)
	if req.MediaTypeID != uuid.Nil && req.MediaTypeID != book.MediaTypeID {
		out = append(out, "media_type_id")
	}
	if !contributorsHeld(req, book.Contributors) {
		out = append(out, "contributors")
	}
	if !idsHeld(req.TagIDs, book.Tags, func(t models.Tag) uuid.UUID { return t.ID }) {
		out = append(out, "tag_ids")
	}
	if !idsHeld(req.GenreIDs, book.Genres, func(g models.Genre) uuid.UUID { return g.ID }) {
		out = append(out, "genre_ids")
	}

	e := req.Edition
	if e == nil || edition == nil {
		return out
	}
	differs("edition.format", e.Format, edition.Format)
	differs("edition.language", e.Language, edition.Language)
	differs("edition.edition_name", e.EditionName, edition.EditionName)
	differs("edition.narrator", e.Narrator, edition.Narrator)
	differs("edition.publisher", e.Publisher, edition.Publisher)
	differs("edition.isbn_10", e.ISBN10, edition.ISBN10)
	differs("edition.isbn_13", e.ISBN13, edition.ISBN13)
	differs("edition.description", e.Description, edition.Description)
	if e.PublishDate != nil && (edition.PublishDate == nil || !e.PublishDate.Equal(*edition.PublishDate)) {
		out = append(out, "edition.publish_date")
	}
	if e.DurationSeconds != nil && (edition.DurationSeconds == nil || *e.DurationSeconds != *edition.DurationSeconds) {
		out = append(out, "edition.duration_seconds")
	}
	if e.PageCount != nil && (edition.PageCount == nil || *e.PageCount != *edition.PageCount) {
		out = append(out, "edition.page_count")
	}
	if e.NarratorContributorID != nil && (edition.NarratorContributorID == nil || *e.NarratorContributorID != *edition.NarratorContributorID) {
		out = append(out, "edition.narrator_contributor_id")
	}
	// The match does not set the copy's acquisition date; set it afterwards.
	if e.AcquiredAt != nil {
		out = append(out, "edition.acquired_at")
	}
	for _, id := range e.Identifiers {
		if strings.TrimSpace(id.Value) != "" && !idHeld(id) {
			out = append(out, "edition.identifiers")
			break
		}
	}
	return out
}

// contributorsHeld reports whether every contributor the request names, by id
// or by name, is already on the book in that role.
func contributorsHeld(req BookRequest, have []models.BookContributor) bool {
	byID := make(map[string]bool, len(have))
	byName := make(map[string]bool, len(have))
	for _, c := range have {
		byID[c.ContributorID.String()+"|"+c.Role] = true
		byName[strings.ToLower(strings.TrimSpace(c.Name))+"|"+c.Role] = true
	}
	for _, c := range req.Contributors {
		if !byID[c.ContributorID.String()+"|"+c.Role] {
			return false
		}
	}
	for _, n := range req.NamedContributors {
		name := strings.TrimSpace(n.Name)
		if name == "" {
			continue
		}
		role := n.Role
		if role == "" {
			role = "author"
		}
		if !byName[strings.ToLower(name)+"|"+role] {
			return false
		}
	}
	return true
}

func idsHeld[T any](want []uuid.UUID, have []T, id func(T) uuid.UUID) bool {
	held := make(map[uuid.UUID]bool, len(have))
	for _, h := range have {
		held[id(h)] = true
	}
	for _, w := range want {
		if !held[w] {
			return false
		}
	}
	return true
}
