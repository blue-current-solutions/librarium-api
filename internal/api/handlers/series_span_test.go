// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725

package handlers

import (
	"encoding/json"
	"testing"
)

// position_end has three states on the wire, and the one that matters most is
// the field left out. The web's arc picker and auto-match post a position and
// nothing else; if absence read as "clear", filing an omnibus under an arc
// would quietly turn "Vols. 1-3" back into volume one.
func TestDecodeSpanEnd(t *testing.T) {
	decode := func(t *testing.T, body string) (set bool, value *float64) {
		t.Helper()
		var b struct {
			PositionEnd json.RawMessage `json:"position_end,omitempty"`
		}
		if err := json.Unmarshal([]byte(body), &b); err != nil {
			t.Fatalf("unmarshal %s: %v", body, err)
		}
		end, err := decodeSpanEnd(b.PositionEnd)
		if err != nil {
			t.Fatalf("decoding %s: %v", body, err)
		}
		return end.Set, end.Value
	}

	t.Run("absent leaves the stored end alone", func(t *testing.T) {
		if set, _ := decode(t, `{}`); set {
			t.Fatal("an absent field was read as a statement about the end")
		}
	})

	t.Run("null clears it", func(t *testing.T) {
		set, v := decode(t, `{"position_end": null}`)
		if !set || v != nil {
			t.Fatalf("got set=%v value=%v, want set with no value", set, v)
		}
	})

	t.Run("a number sets it", func(t *testing.T) {
		set, v := decode(t, `{"position_end": 3}`)
		if !set || v == nil || *v != 3 {
			t.Fatalf("got set=%v value=%v, want 3", set, v)
		}
	})

	t.Run("anything else is refused", func(t *testing.T) {
		if _, err := decodeSpanEnd(json.RawMessage(`"three"`)); err == nil {
			t.Fatal("a string was accepted as an end volume")
		}
	})
}
