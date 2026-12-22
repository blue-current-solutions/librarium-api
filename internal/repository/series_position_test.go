// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725

package repository

import (
	"errors"
	"math"
	"testing"
)

func TestNormaliseSpanEnd(t *testing.T) {
	f := func(v float64) *float64 { return &v }

	if got, err := normaliseSpanEnd(1, nil); err != nil || got != nil {
		t.Errorf("no end: got %v, %v; want nil, nil", got, err)
	}
	if got, err := normaliseSpanEnd(1, f(3)); err != nil || got == nil || *got != 3 {
		t.Errorf("1 to 3: got %v, %v; want 3", got, err)
	}
	// Half positions are real, and a span can end on one.
	if got, err := normaliseSpanEnd(1, f(3.5)); err != nil || got == nil || *got != 3.5 {
		t.Errorf("1 to 3.5: got %v, %v; want 3.5", got, err)
	}
	// A span of one is the position itself, so it is no span rather than an
	// error the reader has to go back and fix.
	if got, err := normaliseSpanEnd(2, f(2)); err != nil || got != nil {
		t.Errorf("2 to 2: got %v, %v; want nil, nil", got, err)
	}
	if _, err := normaliseSpanEnd(3, f(1)); !errors.Is(err, ErrSpanEndsBeforeStart) {
		t.Errorf("3 to 1: got %v, want ErrSpanEndsBeforeStart", err)
	}
}
func TestNormaliseSeriesPosition(t *testing.T) {
	for _, tc := range []struct{ input, want float64 }{{1.04, 1}, {1.05, 1.1}, {-1.05, -1.1}, {99999.94, 99999.9}} {
		got, err := normaliseSeriesPosition(tc.input)
		if err != nil || got != tc.want {
			t.Errorf("position %v: got %v, %v; want %v", tc.input, got, err, tc.want)
		}
	}
	for _, input := range []float64{99999.95, -99999.95, math.NaN(), math.Inf(1)} {
		if _, err := normaliseSeriesPosition(input); !errors.Is(err, ErrInvalidSeriesPosition) {
			t.Errorf("position %v: got %v; want out-of-range error", input, err)
		}
	}
}
