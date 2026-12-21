// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725 (Adaléa)

package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/fireball1725/librarium-api/internal/models"
	"github.com/fireball1725/librarium-api/internal/repository"
	"github.com/google/uuid"
)

// ErrNameRequired is returned for an empty or whitespace-only shelf or tag
// name. Handlers map it to 400 rather than 500 because the caller can fix it.
var ErrNameRequired = errors.New("name is required")

// ErrNameTooLong and ErrColorTooLong exist because tags.name and tags.color are
// VARCHAR(64) and VARCHAR(16): an oversize value would otherwise reach Postgres
// and come back as a 22001 the handler cannot tell from a real failure.
var (
	ErrNameTooLong  = errors.New("name must be 64 characters or fewer")
	ErrColorTooLong = errors.New("color must be 16 characters or fewer")
)

const (
	maxTagNameLen  = 64
	maxTagColorLen = 16
)

// cleanTag trims and validates the fields a tag write shares.
func cleanTag(name, color string) (string, string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", "", ErrNameRequired
	}
	if utf8.RuneCountInString(name) > maxTagNameLen {
		return "", "", ErrNameTooLong
	}
	if utf8.RuneCountInString(color) > maxTagColorLen {
		return "", "", ErrColorTooLong
	}
	return name, color, nil
}

type ShelfService struct {
	shelves *repository.ShelfRepo
	tags    *repository.TagRepo
}

func NewShelfService(shelves *repository.ShelfRepo, tags *repository.TagRepo) *ShelfService {
	return &ShelfService{shelves: shelves, tags: tags}
}

// ─── Shelves ──────────────────────────────────────────────────────────────────

func (s *ShelfService) ListShelves(ctx context.Context, libraryID uuid.UUID, search, tagFilter string) ([]*models.Shelf, error) {
	return s.shelves.List(ctx, libraryID, search, tagFilter)
}

func (s *ShelfService) CreateShelf(ctx context.Context, libraryID, callerID uuid.UUID, name, description, color, icon string, displayOrder int, tagIDs []uuid.UUID) (*models.Shelf, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, ErrNameRequired
	}
	shelf, err := s.shelves.Create(ctx, uuid.New(), libraryID, name, description, color, icon, displayOrder, callerID)
	if err != nil {
		return nil, err
	}
	if tagIDs != nil {
		if err := s.tags.SetShelfTags(ctx, shelf.ID, tagIDs); err != nil {
			return nil, fmt.Errorf("setting shelf tags: %w", err)
		}
		shelf, err = s.shelves.FindByID(ctx, shelf.ID)
		if err != nil {
			return nil, err
		}
	}
	return shelf, nil
}

func (s *ShelfService) UpdateShelf(ctx context.Context, id uuid.UUID, name, description, color, icon string, displayOrder int, tagIDs []uuid.UUID) (*models.Shelf, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, ErrNameRequired
	}
	shelf, err := s.shelves.Update(ctx, id, name, description, color, icon, displayOrder)
	if err != nil {
		return nil, err
	}
	if tagIDs != nil {
		if err := s.tags.SetShelfTags(ctx, shelf.ID, tagIDs); err != nil {
			return nil, fmt.Errorf("setting shelf tags: %w", err)
		}
		shelf, err = s.shelves.FindByID(ctx, shelf.ID)
		if err != nil {
			return nil, err
		}
	}
	return shelf, nil
}

func (s *ShelfService) DeleteShelf(ctx context.Context, id uuid.UUID) error {
	return s.shelves.Delete(ctx, id)
}

func (s *ShelfService) ListBookShelves(ctx context.Context, libraryID, bookID uuid.UUID) ([]*models.Shelf, error) {
	return s.shelves.FindByBook(ctx, libraryID, bookID)
}

func (s *ShelfService) ListShelfBooks(ctx context.Context, shelfID uuid.UUID) ([]*models.Book, error) {
	return s.shelves.ListBooks(ctx, shelfID)
}

func (s *ShelfService) AddBookToShelf(ctx context.Context, shelfID, bookID, callerID uuid.UUID) error {
	return s.shelves.AddBook(ctx, shelfID, bookID, callerID)
}

func (s *ShelfService) RemoveBookFromShelf(ctx context.Context, shelfID, bookID uuid.UUID) error {
	return s.shelves.RemoveBook(ctx, shelfID, bookID)
}

// ─── Tags ─────────────────────────────────────────────────────────────────────

func (s *ShelfService) ListTags(ctx context.Context, libraryID uuid.UUID) ([]*models.Tag, error) {
	return s.tags.List(ctx, libraryID)
}

func (s *ShelfService) CreateTag(ctx context.Context, libraryID, callerID uuid.UUID, name, color string) (*models.Tag, error) {
	name, color, err := cleanTag(name, color)
	if err != nil {
		return nil, err
	}
	return s.tags.Create(ctx, uuid.New(), libraryID, name, color, callerID)
}

func (s *ShelfService) UpdateTag(ctx context.Context, id uuid.UUID, name, color string) (*models.Tag, error) {
	name, color, err := cleanTag(name, color)
	if err != nil {
		return nil, err
	}
	return s.tags.Update(ctx, id, name, color)
}

func (s *ShelfService) DeleteTag(ctx context.Context, id uuid.UUID) error {
	return s.tags.Delete(ctx, id)
}
