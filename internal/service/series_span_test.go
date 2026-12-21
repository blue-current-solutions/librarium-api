// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725

package service

import (
	"errors"
	"testing"
)

func TestNormaliseSpanEnd(t *testing.T) {
	f := func(v float64) *float64 { return &v }

	if got, err := NormaliseSpanEnd(1, nil); err != nil || got != nil {
		t.Errorf("no end: got %v, %v; want nil, nil", got, err)
	}
	if got, err := NormaliseSpanEnd(1, f(3)); err != nil || got == nil || *got != 3 {
		t.Errorf("1 to 3: got %v, %v; want 3", got, err)
	}
	// Half positions are real, and a span can end on one.
	if got, err := NormaliseSpanEnd(1, f(3.5)); err != nil || got == nil || *got != 3.5 {
		t.Errorf("1 to 3.5: got %v, %v; want 3.5", got, err)
	}
	// A span of one is the position itself, so it is no span rather than an
	// error the reader has to go back and fix.
	if got, err := NormaliseSpanEnd(2, f(2)); err != nil || got != nil {
		t.Errorf("2 to 2: got %v, %v; want nil, nil", got, err)
	}
	if _, err := NormaliseSpanEnd(3, f(1)); !errors.Is(err, ErrSpanEndsBeforeStart) {
		t.Errorf("3 to 1: got %v, want ErrSpanEndsBeforeStart", err)
	}
}
