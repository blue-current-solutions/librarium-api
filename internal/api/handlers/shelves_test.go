// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725 (Adaléa)

package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fireball1725/librarium-api/internal/repository"
	"github.com/fireball1725/librarium-api/internal/service"
)

// Client mistakes on a tag or shelf write have to come back as 4xx. A 500 tells
// the client to retry and pages whoever reads the logs for a typo.

func TestWriteTagErrorStatuses(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"blank name", service.ErrNameRequired, http.StatusBadRequest},
		{"name too long", service.ErrNameTooLong, http.StatusBadRequest},
		{"color too long", service.ErrColorTooLong, http.StatusBadRequest},
		{"duplicate", repository.ErrDuplicate, http.StatusConflict},
		{"duplicate wrapped", fmt.Errorf("inserting tag: %w", repository.ErrDuplicate), http.StatusConflict},
		{"missing", repository.ErrNotFound, http.StatusNotFound},
		{"anything else", errors.New("connection reset"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			writeTagError(w, httptest.NewRequest(http.MethodPost, "/", nil), tc.err)
			if w.Code != tc.want {
				t.Fatalf("want %d, got %d (%s)", tc.want, w.Code, w.Body)
			}
		})
	}
}

func TestWriteShelfErrorStatuses(t *testing.T) {
	cases := []struct {
		err  error
		want int
	}{
		{service.ErrNameRequired, http.StatusBadRequest},
		{repository.ErrNotFound, http.StatusNotFound},
		{errors.New("connection reset"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		writeShelfError(w, httptest.NewRequest(http.MethodPost, "/", nil), tc.err)
		if w.Code != tc.want {
			t.Errorf("%v: want %d, got %d", tc.err, tc.want, w.Code)
		}
	}
}

func TestDecodeShelfRequest(t *testing.T) {
	post := func(body string) error {
		_, err := decodeShelfRequest(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
		return err
	}
	if err := post(`{"name":"   "}`); !errors.Is(err, service.ErrNameRequired) {
		t.Errorf("blank name: want ErrNameRequired, got %v", err)
	}
	if err := post(`not json`); err == nil || !strings.Contains(err.Error(), "JSON") {
		t.Errorf("bad body: want a message saying JSON, got %v", err)
	}
	if err := post(`{"name":"Favourites"}`); err != nil {
		t.Errorf("valid body: %v", err)
	}
}
