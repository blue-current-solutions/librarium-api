// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725 (Adaléa)

package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fireball1725/librarium-api/internal/providers"
	"github.com/fireball1725/librarium-api/internal/service"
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

type offlineSearchProvider struct{}

func (offlineSearchProvider) Configure(map[string]string) {}
func (offlineSearchProvider) Enabled() bool               { return true }
func (offlineSearchProvider) Info() providers.ProviderInfo {
	return providers.ProviderInfo{Name: "offline", DisplayName: "Offline Provider"}
}
func (offlineSearchProvider) SearchBooks(context.Context, string) ([]*providers.BookResult, error) {
	return nil, errors.New("network down")
}
func (offlineSearchProvider) SearchSeries(context.Context, string) ([]providers.SeriesResult, error) {
	return nil, errors.New("network down")
}

func TestProviderSearch_OutageIsStructuredOnlyForOptIn(t *testing.T) {
	registry := providers.NewRegistry()
	registry.Register(offlineSearchProvider{})
	h := NewProviderHandler(service.NewProviderService(registry, nil))
	for path, handler := range map[string]http.HandlerFunc{
		"/lookup/books":  h.SearchBooks,
		"/lookup/series": h.SearchSeries,
	} {
		for _, tc := range []struct {
			query string
			optIn bool
		}{
			{"?q=x", false},
			{"?q=x&include_providers=false", false},
			{"?q=x&include_providers=invalid", false},
			{"?q=x&include_providers=true", true},
		} {
			t.Run(path+tc.query, func(t *testing.T) {
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path+tc.query, nil))
				var env searchEnvelope
				if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
					t.Fatal(err)
				}
				if !tc.optIn {
					if w.Code != http.StatusOK || string(env.Data) != "[]" || env.Code != "" || env.Error != "" {
						t.Fatalf("got %d %s; want legacy 200 with empty data array", w.Code, w.Body)
					}
					return
				}
				if w.Code != http.StatusBadGateway || env.Code != "providers_unavailable" || !strings.Contains(env.Error, "Offline Provider") {
					t.Fatalf("got %d %s; want 502 providers_unavailable naming the provider", w.Code, w.Body)
				}
				var report struct {
					Results   json.RawMessage            `json:"results"`
					Providers []providers.ProviderStatus `json:"providers"`
				}
				if err := json.Unmarshal(env.Data, &report); err != nil || string(report.Results) != "[]" || len(report.Providers) != 1 || report.Providers[0].Status != providers.StatusError {
					t.Fatalf("got %s; want empty results and one error status", env.Data)
				}
			})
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
