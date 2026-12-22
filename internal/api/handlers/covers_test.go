// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725 (Adaléa)

package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/fireball1725/librarium-api/internal/service"
)

// Each cover failure the remote host causes gets its own status and a message
// naming the host. A DNS miss used to come back as a bare 500.
func TestCoverFetchError(t *testing.T) {
	const coverURL = "https://covers.example/b/123.jpg"
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantMsg    string
	}{
		{"upstream 404", service.ErrUpstreamHTTP{StatusCode: 404},
			http.StatusBadGateway, "cover provider returned 404"},
		{"upstream 429", service.ErrUpstreamHTTP{StatusCode: 429},
			http.StatusBadGateway, "cover provider is rate-limiting requests, try again later"},
		{"invalid url", service.ErrCoverURLInvalid,
			http.StatusBadRequest, "url must be an http or https URL"},
		{"unreachable", fmt.Errorf("%w covers.example: dial tcp: no such host", service.ErrCoverUnreachable),
			http.StatusBadGateway, "couldn't reach cover host covers.example"},
		{"timeout", fmt.Errorf("%w: covers.example: deadline", service.ErrCoverTimeout),
			http.StatusGatewayTimeout, "cover host covers.example took too long to respond"},
		{"not an image", fmt.Errorf("%w: covers.example sent text/html", service.ErrCoverNotImage),
			http.StatusBadGateway, "covers.example did not return an image"},
		{"too large", service.ErrCoverTooLarge,
			http.StatusBadGateway, "cover image is larger than 10 MB"},
	}
	for _, c := range cases {
		status, msg, ok := coverFetchError(c.err, coverURL)
		if !ok || status != c.wantStatus || msg != c.wantMsg {
			t.Errorf("%s: got (%d, %q, %v), want (%d, %q, true)", c.name, status, msg, ok, c.wantStatus, c.wantMsg)
		}
	}

	// Anything else is ours, and stays a 500.
	if _, _, ok := coverFetchError(errors.New("writing cover file: disk full"), coverURL); ok {
		t.Error("a storage error was mapped to a gateway status")
	}
}
