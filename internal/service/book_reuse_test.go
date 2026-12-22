// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725 (Adaléa)

package service

import (
	"reflect"
	"testing"
	"time"

	"github.com/fireball1725/librarium-api/internal/models"
	"github.com/fireball1725/librarium-api/internal/repository"
	"github.com/google/uuid"
)

func TestUnappliedFields(t *testing.T) {
	mediaType, author, tag, genre := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	pages := 320
	published := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	book := &models.Book{
		Title:        "Original Title",
		Subtitle:     "A Novel",
		MediaTypeID:  mediaType,
		Description:  "Stored blurb",
		Contributors: []models.BookContributor{{ContributorID: author, Name: "Ann Author", Role: "author"}},
		Tags:         []models.Tag{{ID: tag}},
		Genres:       []models.Genre{{ID: genre}},
	}
	edition := &models.BookEdition{
		Format:      "paperback",
		Publisher:   "Stored Press",
		ISBN13:      "9780000000002",
		PageCount:   &pages,
		PublishDate: &published,
	}
	heldUPC := models.EditionIdentifierInput{Scheme: "upc", Value: "012345678905"}
	idHeld := func(id models.EditionIdentifierInput) bool { return id == heldUPC }

	// same is a request that says nothing the stored record doesn't.
	same := func() BookRequest {
		p, d := pages, published
		return BookRequest{
			Title:             " Original Title ",
			MediaTypeID:       mediaType,
			Contributors:      nil,
			NamedContributors: []NamedContributor{{Name: "ann author"}},
			TagIDs:            []uuid.UUID{tag},
			GenreIDs:          []uuid.UUID{genre},
			Edition: &EditionRequest{
				Format: "paperback", ISBN13: "9780000000002", PageCount: &p, PublishDate: &d,
				IsPrimary: true, Identifiers: []models.EditionIdentifierInput{heldUPC},
			},
		}
	}

	cases := []struct {
		name   string
		change func(*BookRequest)
		want   []string
	}{
		{"rescan of the same book", func(*BookRequest) {}, []string{}},
		{"empty fields are not reported", func(r *BookRequest) {
			r.Title, r.Edition.Format, r.Edition.PageCount = "", "", nil
		}, []string{}},
		{"new title and blurb", func(r *BookRequest) {
			r.Title, r.Description = "Changed Title", "New blurb"
		}, []string{"title", "description"}},
		{"different media type", func(r *BookRequest) { r.MediaTypeID = uuid.New() }, []string{"media_type_id"}},
		{"contributor by id in another role", func(r *BookRequest) {
			r.Contributors = append(r.Contributors, repository.ContributorInput{ContributorID: author, Role: "illustrator"})
		}, []string{"contributors"}},
		{"contributor by name not on the book", func(r *BookRequest) {
			r.NamedContributors = append(r.NamedContributors, NamedContributor{Name: "Someone Else"})
		}, []string{"contributors"}},
		{"extra tag and genre", func(r *BookRequest) {
			r.TagIDs = append(r.TagIDs, uuid.New())
			r.GenreIDs = append(r.GenreIDs, uuid.New())
		}, []string{"tag_ids", "genre_ids"}},
		{"edition fields", func(r *BookRequest) {
			other, later := 99, published.AddDate(1, 0, 0)
			r.Edition.Publisher = "Other Press"
			r.Edition.PageCount = &other
			r.Edition.PublishDate = &later
			r.Edition.ISBN10 = "0000000000"
		}, []string{"edition.publisher", "edition.isbn_10", "edition.publish_date", "edition.page_count"}},
		{"acquisition date always reported", func(r *BookRequest) {
			r.Edition.AcquiredAt = &published
		}, []string{"edition.acquired_at"}},
		{"identifier the edition lacks", func(r *BookRequest) {
			r.Edition.Identifiers = append(r.Edition.Identifiers, models.EditionIdentifierInput{Scheme: "ean", Value: "5012345678900"})
		}, []string{"edition.identifiers"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := same()
			tc.change(&req)
			got := unappliedFields(req, book, edition, idHeld)
			if got == nil {
				t.Fatal("got nil, want an empty slice so the response is [] not null")
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}
