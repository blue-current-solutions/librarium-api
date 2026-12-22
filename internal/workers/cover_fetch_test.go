// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725 (Adaléa)

package workers

import (
	"errors"
	"strings"
	"testing"

	"github.com/fireball1725/librarium-api/internal/providers"
)

func TestFetchFirstCover(t *testing.T) {
	covers := []providers.CoverOption{
		{Source: "google_books", CoverURL: "https://a.example/1.jpg"},
		{Source: "openlibrary", CoverURL: "https://b.example/1.jpg"},
	}

	t.Run("falls through to the next provider", func(t *testing.T) {
		var tried []string
		err := fetchFirstCover(covers, func(c providers.CoverOption) error {
			tried = append(tried, c.Source)
			if c.Source == "google_books" {
				return errors.New("cover URL returned 404")
			}
			return nil
		})
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if strings.Join(tried, ",") != "google_books,openlibrary" {
			t.Errorf("tried %v", tried)
		}
	})

	t.Run("stops at the first that works", func(t *testing.T) {
		calls := 0
		_ = fetchFirstCover(covers, func(providers.CoverOption) error { calls++; return nil })
		if calls != 1 {
			t.Errorf("calls = %d, want 1", calls)
		}
	})

	// Every URL failing used to be recorded as "no update", the same as a
	// book that never needed a cover.
	t.Run("all fail is a failure, not no update", func(t *testing.T) {
		err := fetchFirstCover(covers, func(c providers.CoverOption) error {
			return errors.New("couldn't reach cover host " + c.Source)
		})
		if !errors.Is(err, ErrCoverFetchFailed) {
			t.Fatalf("err = %v, want ErrCoverFetchFailed", err)
		}
		if errors.Is(err, ErrNoUpdate) {
			t.Error("all-failed matched ErrNoUpdate")
		}
		for _, want := range []string{"google_books", "openlibrary"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("err %q doesn't name %s", err, want)
			}
		}
	})
}
