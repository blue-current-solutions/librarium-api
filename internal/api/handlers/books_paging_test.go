// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725

package handlers

import (
	"net/http/httptest"
	"testing"
)

// The list responses echo opts.Page and opts.PerPage. A request with no paging
// parameters used to leave PerPage at zero here, because the defaults were only
// applied to the repository's copy, so the client was told "per_page": 0 for a
// page of 25 rows. These pin the values the handlers go on to echo.
func TestParseListBooksOptsPaging(t *testing.T) {
	for name, tc := range map[string]struct {
		query       string
		wantPage    int
		wantPerPage int
	}{
		"no paging parameters": {"", 1, 25},
		"explicit values":      {"?page=3&per_page=50", 3, 50},
		"page without size":    {"?page=2", 2, 25},
		"size without page":    {"?per_page=10", 1, 10},
		"zero and negative":    {"?page=0&per_page=-5", 1, 25},
		"not numbers":          {"?page=x&per_page=y", 1, 25},
		"over the cap":         {"?per_page=500", 1, 25},
		"exactly the cap":      {"?per_page=200", 1, 200},
	} {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/api/v1/libraries/x/books"+tc.query, nil)
			opts, _, err := parseListBooksOpts(r)
			if err != nil {
				t.Fatal(err)
			}
			if opts.Page != tc.wantPage || opts.PerPage != tc.wantPerPage {
				t.Fatalf("got page=%d per_page=%d, want page=%d per_page=%d",
					opts.Page, opts.PerPage, tc.wantPage, tc.wantPerPage)
			}
		})
	}
}
