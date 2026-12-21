// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725 (Adaléa)

package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fireball1725/librarium-api/internal/providers"
)

type searchEnvelope struct {
	Data  json.RawMessage `json:"data"`
	Error string          `json:"error"`
	Code  string          `json:"code"`
}

func runWriteSearch(t *testing.T, url string, results []providers.SeriesResult, statuses []providers.ProviderStatus) (int, searchEnvelope) {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, url, nil)
	writeSearch(w, r, results, statuses, func(st []providers.ProviderStatus) any {
		return SeriesSearchReport{Results: results, Providers: st}
	})
	var env searchEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decoding %q: %v", w.Body.String(), err)
	}
	return w.Code, env
}

// Web, iOS and MCP all read the bare array, so it stays the default.
func TestWriteSearch_DefaultIsTheBareArray(t *testing.T) {
	statuses := []providers.ProviderStatus{
		{Name: "mangadex", DisplayName: "MangaDex", Status: providers.StatusNoRecord},
	}
	code, env := runWriteSearch(t, "/lookup/series?q=x", []providers.SeriesResult{}, statuses)
	if code != http.StatusOK || string(env.Data) != "[]" {
		t.Fatalf("code %d, data %s: want 200 and []", code, env.Data)
	}
}

func TestWriteSearch_IncludeProvidersReturnsTheReport(t *testing.T) {
	results := []providers.SeriesResult{{Provider: "mangadex", Name: "Naruto"}}
	statuses := []providers.ProviderStatus{
		{Name: "mangadex", DisplayName: "MangaDex", Status: providers.StatusAnswered},
		{Name: "hardcover", DisplayName: "Hardcover", Status: providers.StatusError},
	}
	code, env := runWriteSearch(t, "/lookup/series?q=naruto&include_providers=true", results, statuses)
	if code != http.StatusOK {
		t.Fatalf("code %d, want 200", code)
	}
	var report SeriesSearchReport
	if err := json.Unmarshal(env.Data, &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Results) != 1 || len(report.Providers) != 2 || report.Providers[1].Status != providers.StatusError {
		t.Fatalf("report %+v", report)
	}
}

// With no providers enabled there's nothing to fail: an empty report, with
// arrays rather than nulls, which the web client would crash on.
func TestWriteSearch_NoProvidersIsAnEmptyReport(t *testing.T) {
	code, env := runWriteSearch(t, "/lookup/series?q=x&include_providers=1", []providers.SeriesResult{}, nil)
	if code != http.StatusOK || string(env.Data) != `{"results":[],"providers":[]}` {
		t.Fatalf("code %d, data %s", code, env.Data)
	}
}

// Reported against 26.11.0: with the API offline, series search answered
// 200 [] and the client said nothing matched.
func TestWriteSearch_EveryProviderDownIs502(t *testing.T) {
	statuses := []providers.ProviderStatus{
		{Name: "mangadex", DisplayName: "MangaDex", Status: providers.StatusError},
		{Name: "hardcover", DisplayName: "Hardcover", Status: providers.StatusMissed},
	}
	for _, url := range []string{"/lookup/series?q=naruto", "/lookup/series?q=naruto&include_providers=true"} {
		code, env := runWriteSearch(t, url, []providers.SeriesResult{}, statuses)
		if code != http.StatusBadGateway || env.Code != "providers_unavailable" {
			t.Fatalf("%s: code %d, error code %q, want 502 providers_unavailable", url, code, env.Code)
		}
		if !strings.Contains(env.Error, "MangaDex or Hardcover") {
			t.Errorf("%s: message %q should name the providers", url, env.Error)
		}
		var report SeriesSearchReport
		if err := json.Unmarshal(env.Data, &report); err != nil || len(report.Providers) != 2 {
			t.Errorf("%s: data %s should hold the report", url, env.Data)
		}
	}
}

func TestUnreachableMessage(t *testing.T) {
	st := func(names ...string) []providers.ProviderStatus {
		out := make([]providers.ProviderStatus, len(names))
		for i, n := range names {
			out[i] = providers.ProviderStatus{Name: strings.ToLower(n), DisplayName: n}
		}
		return out
	}
	for _, tc := range []struct {
		statuses []providers.ProviderStatus
		want     string
	}{
		{st("Open Library"), "Couldn't reach Open Library,"},
		{st("Open Library", "Google Books"), "Couldn't reach Open Library or Google Books,"},
		{st("Open Library", "Google Books", "Hardcover"), "Couldn't reach Open Library, Google Books or Hardcover,"},
		{[]providers.ProviderStatus{{Name: "isfdb"}}, "Couldn't reach isfdb,"},
	} {
		if got := unreachableMessage(tc.statuses); !strings.HasPrefix(got, tc.want) {
			t.Errorf("got %q, want prefix %q", got, tc.want)
		}
	}
}
