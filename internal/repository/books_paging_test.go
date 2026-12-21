// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725

package repository

import "testing"

func TestNormalizePaging(t *testing.T) {
	for name, tc := range map[string]struct{ page, perPage, wantPage, wantPerPage int }{
		"unset":        {0, 0, 1, DefaultBooksPerPage},
		"negative":     {-1, -1, 1, DefaultBooksPerPage},
		"kept":         {4, 60, 4, 60},
		"at the cap":   {1, MaxBooksPerPage, 1, MaxBooksPerPage},
		"over the cap": {1, MaxBooksPerPage + 1, 1, DefaultBooksPerPage},
	} {
		t.Run(name, func(t *testing.T) {
			page, perPage := NormalizePaging(tc.page, tc.perPage)
			if page != tc.wantPage || perPage != tc.wantPerPage {
				t.Fatalf("got %d/%d, want %d/%d", page, perPage, tc.wantPage, tc.wantPerPage)
			}
		})
	}
}
