// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725 (Adaléa)

package providers

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

// scriptedSearchProvider answers both title and series search the way it is
// told to: fail, come back empty, hang, or return one result.
type scriptedSearchProvider struct {
	name  string
	err   error
	empty bool
	delay time.Duration
}

func (p *scriptedSearchProvider) Info() ProviderInfo {
	return ProviderInfo{Name: p.name, DisplayName: "Display " + p.name, Capabilities: []string{CapBookSearch, CapSeriesName}}
}
func (p *scriptedSearchProvider) Configure(map[string]string) {}
func (p *scriptedSearchProvider) Enabled() bool               { return true }

func (p *scriptedSearchProvider) wait(ctx context.Context) error {
	select {
	case <-time.After(p.delay):
		return p.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *scriptedSearchProvider) SearchBooks(ctx context.Context, _ string) ([]*BookResult, error) {
	if err := p.wait(ctx); err != nil || p.empty {
		return nil, err
	}
	return []*BookResult{{Provider: p.name, Title: p.name}}, nil
}

func (p *scriptedSearchProvider) SearchSeries(ctx context.Context, _ string) ([]SeriesResult, error) {
	if err := p.wait(ctx); err != nil || p.empty {
		return nil, err
	}
	return []SeriesResult{{Provider: p.name, Name: p.name}}, nil
}

type scriptedBarcodeProvider struct{ *scriptedSearchProvider }

func (p scriptedBarcodeProvider) LookupByISBN(ctx context.Context, _ string) (*BookResult, error) {
	if err := p.wait(ctx); err != nil || p.empty {
		return nil, err
	}
	return &BookResult{Provider: p.name, Title: p.name}, nil
}

func (p scriptedBarcodeProvider) LookupByUPC(ctx context.Context, code string) (*BookResult, error) {
	return p.LookupByISBN(ctx, code)
}

func withSearchOverallDeadline(t *testing.T, d time.Duration) {
	t.Helper()
	orig := searchOverallDeadline
	searchOverallDeadline = d
	t.Cleanup(func() { searchOverallDeadline = orig })
}

func statusByName(statuses []ProviderStatus) map[string]ProviderStatus {
	out := make(map[string]ProviderStatus, len(statuses))
	for _, st := range statuses {
		out[st.Name] = st
	}
	return out
}

// Reported against 26.11.0: with the API cut off from the internet, title and
// series search answered an empty list, and the client said "nothing found"
// rather than that the providers couldn't be reached.
func TestSearchReports_SayWhatEachProviderDid(t *testing.T) {
	r := NewRegistry()
	r.Register(&scriptedSearchProvider{name: "ok"})
	r.Register(&scriptedSearchProvider{name: "empty", empty: true})
	r.Register(&scriptedSearchProvider{name: "down", err: errors.New("dial tcp: no route to host")})

	want := map[string]string{"ok": StatusAnswered, "empty": StatusNoRecord, "down": StatusError}

	books, bookStatuses := r.SearchBooksReport(context.Background(), "dune")
	series, seriesStatuses := r.SearchSeriesReport(context.Background(), "naruto")
	if len(books) != 1 || len(series) != 1 {
		t.Fatalf("books %+v, series %+v: want one result each, from ok", books, series)
	}
	for label, statuses := range map[string][]ProviderStatus{"book": bookStatuses, "series": seriesStatuses} {
		if len(statuses) != 3 {
			t.Fatalf("%s: got %d statuses, want 3: %+v", label, len(statuses), statuses)
		}
		got := statusByName(statuses)
		for name, status := range want {
			if got[name].Status != status {
				t.Errorf("%s: %s status = %q, want %q", label, name, got[name].Status, status)
			}
			if got[name].DisplayName != "Display "+name {
				t.Errorf("%s: %s display name = %q", label, name, got[name].DisplayName)
			}
		}
		if NoneReached(statuses) {
			t.Errorf("%s: NoneReached = true with a provider that answered", label)
		}
	}
}

func TestSearchReports_EveryProviderDownIsNoneReached(t *testing.T) {
	r := NewRegistry()
	r.Register(&scriptedSearchProvider{name: "a", err: errors.New("boom")})
	r.Register(&scriptedSearchProvider{name: "b", err: errors.New("boom")})

	books, statuses := r.SearchBooksReport(context.Background(), "dune")
	if len(books) != 0 || !NoneReached(statuses) {
		t.Fatalf("books %+v, statuses %+v: want no results and NoneReached", books, statuses)
	}
	_, statuses = r.SearchSeriesReport(context.Background(), "naruto")
	if !NoneReached(statuses) {
		t.Fatalf("series statuses %+v: want NoneReached", statuses)
	}
}

func TestProviderReports_FastErrorDoesNotStartGracePeriod(t *testing.T) {
	type report func(*Registry, context.Context) (int, []ProviderStatus)
	for name, run := range map[string]report{
		"book": func(r *Registry, ctx context.Context) (int, []ProviderStatus) {
			results, statuses := r.SearchBooksReport(ctx, "dune")
			return len(results), statuses
		},
		"series": func(r *Registry, ctx context.Context) (int, []ProviderStatus) {
			results, statuses := r.SearchSeriesReport(ctx, "naruto")
			return len(results), statuses
		},
		"isbn": func(r *Registry, ctx context.Context) (int, []ProviderStatus) {
			results, statuses := r.LookupISBNReport(ctx, "9780441172719")
			return len(results), statuses
		},
		"upc": func(r *Registry, ctx context.Context) (int, []ProviderStatus) {
			results, statuses := r.LookupUPCReport(ctx, "036000291452")
			return len(results), statuses
		},
	} {
		t.Run(name, func(t *testing.T) {
			for _, tc := range []struct {
				status string
				empty  bool
				count  int
			}{
				{status: StatusAnswered, count: 1},
				{status: StatusNoRecord, empty: true},
			} {
				t.Run(tc.status, func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						r := NewRegistry()
						r.Register(scriptedBarcodeProvider{&scriptedSearchProvider{name: "down", err: errors.New("offline")}})
						// Slower than either grace period, but inside both overall deadlines.
						r.Register(scriptedBarcodeProvider{&scriptedSearchProvider{name: "healthy", delay: 7 * time.Second, empty: tc.empty}})
						ctx, cancel := context.WithCancel(context.Background())
						defer cancel()
						count, statuses := run(r, ctx)
						got := statusByName(statuses)
						if count != tc.count || got["down"].Status != StatusError || got["healthy"].Status != tc.status || NoneReached(statuses) {
							t.Fatalf("got %d results and %+v; want %d results, an error and %s", count, statuses, tc.count, tc.status)
						}
					})
				})
			}
		})
	}
}

// A search where every provider hangs has to come back before the server's
// WriteTimeout cuts the connection, and say the providers missed rather than
// drop them. Live, the request was cut at 15s and nginx answered a bare 502.
func TestSearchReports_OverallDeadlineMarksHungProvidersMissed(t *testing.T) {
	withSearchOverallDeadline(t, 50*time.Millisecond)

	r := NewRegistry()
	r.Register(&scriptedSearchProvider{name: "hung", delay: time.Minute})

	for label, search := range map[string]func() []ProviderStatus{
		"book": func() []ProviderStatus {
			_, st := r.SearchBooksReport(context.Background(), "dune")
			return st
		},
		"series": func() []ProviderStatus {
			_, st := r.SearchSeriesReport(context.Background(), "naruto")
			return st
		},
	} {
		start := time.Now()
		statuses := search()
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("%s: took %s, want the overall deadline to end it", label, elapsed)
		}
		if len(statuses) != 1 || statuses[0].Status != StatusMissed || statuses[0].Millis != 0 {
			t.Fatalf("%s: statuses %+v, want one missed", label, statuses)
		}
		if !NoneReached(statuses) {
			t.Fatalf("%s: NoneReached = false when the only provider missed", label)
		}
	}
}

// A straggler cut off by searchDeadline after another provider answered is
// reported as missed, not left out.
func TestSearchBooksReport_StragglerIsMissed(t *testing.T) {
	withSearchDeadline(t, 50*time.Millisecond)

	r := NewRegistry()
	r.Register(&scriptedSearchProvider{name: "fast"})
	r.Register(&scriptedSearchProvider{name: "slow", delay: time.Minute})

	out, statuses := r.SearchBooksReport(context.Background(), "dune")
	got := statusByName(statuses)
	if len(out) != 1 || got["fast"].Status != StatusAnswered || got["slow"].Status != StatusMissed {
		t.Fatalf("results %+v, statuses %+v", out, statuses)
	}
}

// Background work that marks itself Unhurried has no overall deadline, the
// same as an Unhurried ISBN lookup.
func TestSearchBooksReport_UnhurriedIgnoresOverallDeadline(t *testing.T) {
	withSearchOverallDeadline(t, 20*time.Millisecond)

	r := NewRegistry()
	r.Register(&scriptedSearchProvider{name: "slow", delay: 80 * time.Millisecond})

	out, statuses := r.SearchBooksReport(Unhurried(context.Background()), "dune")
	if len(out) != 1 || statuses[0].Status != StatusAnswered {
		t.Fatalf("results %+v, statuses %+v: want the slow provider's answer", out, statuses)
	}
}

func TestNoneReached(t *testing.T) {
	for _, tc := range []struct {
		name     string
		statuses []ProviderStatus
		want     bool
	}{
		{"no providers asked", nil, false},
		{"all error", []ProviderStatus{{Status: StatusError}, {Status: StatusError}}, true},
		{"error and missed", []ProviderStatus{{Status: StatusError}, {Status: StatusMissed}}, true},
		{"one no_record", []ProviderStatus{{Status: StatusError}, {Status: StatusNoRecord}}, false},
		{"one answered", []ProviderStatus{{Status: StatusMissed}, {Status: StatusAnswered}}, false},
	} {
		if got := NoneReached(tc.statuses); got != tc.want {
			t.Errorf("%s: NoneReached = %v, want %v", tc.name, got, tc.want)
		}
	}
}
