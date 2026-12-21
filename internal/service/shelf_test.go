// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725 (Adaléa)

package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// These cases all fail validation before the service touches a repository, so
// the zero-repo service is enough and no database is needed.
func TestShelfServiceRejectsBadInputBeforeStoring(t *testing.T) {
	svc := NewShelfService(nil, nil)
	ctx := context.Background()
	id := uuid.New()

	cases := []struct {
		name  string
		tag   string
		color string
		want  error
	}{
		{"empty name", "", "", ErrNameRequired},
		{"blank name", "  \t ", "", ErrNameRequired},
		{"name over 64 characters", strings.Repeat("a", 65), "", ErrNameTooLong},
		{"color over 16 characters", "ok", strings.Repeat("#", 17), ErrColorTooLong},
	}
	for _, tc := range cases {
		t.Run("create tag: "+tc.name, func(t *testing.T) {
			if _, err := svc.CreateTag(ctx, id, id, tc.tag, tc.color); !errors.Is(err, tc.want) {
				t.Fatalf("want %v, got %v", tc.want, err)
			}
		})
		t.Run("update tag: "+tc.name, func(t *testing.T) {
			if _, err := svc.UpdateTag(ctx, id, tc.tag, tc.color); !errors.Is(err, tc.want) {
				t.Fatalf("want %v, got %v", tc.want, err)
			}
		})
	}

	for _, name := range []string{"", "   "} {
		if _, err := svc.CreateShelf(ctx, id, id, name, "", "", "", 0, nil); !errors.Is(err, ErrNameRequired) {
			t.Errorf("create shelf %q: want ErrNameRequired, got %v", name, err)
		}
		if _, err := svc.UpdateShelf(ctx, id, name, "", "", "", 0, nil); !errors.Is(err, ErrNameRequired) {
			t.Errorf("update shelf %q: want ErrNameRequired, got %v", name, err)
		}
	}
}

func TestCleanTagTrimsAndCountsCharacters(t *testing.T) {
	name, _, err := cleanTag("  Sci-fi  ", "")
	if err != nil || name != "Sci-fi" {
		t.Fatalf("want trimmed name, got %q, %v", name, err)
	}
	// 64 multi-byte characters is 128 bytes but still fits VARCHAR(64).
	if _, _, err := cleanTag(strings.Repeat("é", 64), ""); err != nil {
		t.Fatalf("64 characters should pass, got %v", err)
	}
}
