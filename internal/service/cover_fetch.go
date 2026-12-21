// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725 (Adaléa)

package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/fireball1725/librarium-api/internal/config"
)

// Cover download failures. Each one is the remote host's doing rather than
// ours, so the handler maps them to a 4xx or 5xx gateway status with a message
// the user can act on instead of a bare 500.
var (
	// ErrCoverURLInvalid is a URL that isn't an absolute http or https URL.
	ErrCoverURLInvalid = errors.New("cover URL must be an http or https URL")
	// ErrCoverUnreachable is a DNS, connection, TLS or other transport
	// failure: the host never gave us a response.
	ErrCoverUnreachable = errors.New("couldn't reach cover host")
	// ErrCoverTimeout is a host that didn't finish answering in coverFetchTimeout.
	ErrCoverTimeout = errors.New("cover host took too long to respond")
	// ErrCoverNotImage is a response whose bytes aren't a PNG, JPEG, GIF or
	// WebP image, whatever its Content-Type header claims.
	ErrCoverNotImage = errors.New("cover URL did not return an image")
	// ErrCoverTooLarge is an image over maxCoverBytes.
	ErrCoverTooLarge = errors.New("cover image is larger than 10 MB")
)

// Leave time for API middleware and writing the JSON error before the
// server's write deadline. The client timeout covers redirects and reads
// until the response body is finished, not just the initial connection.
const coverFetchTimeout = config.HTTPWriteTimeout - 5*time.Second

// maxCoverBytes matches the upload limit in api/uploads. An image over it is
// refused rather than cut short: a truncated file was stored and served as a
// broken cover.
const maxCoverBytes = 10 << 20

var defaultCoverClient = &http.Client{Timeout: coverFetchTimeout}

// allowedCoverTypes mirrors the upload allowlist in api/uploads, which the
// service layer can't import. SVG stays out: it can carry script.
var allowedCoverTypes = map[string]struct{}{
	"image/png":  {},
	"image/jpeg": {},
	"image/gif":  {},
	"image/webp": {},
}

func (s *BookService) coverHTTPClient() *http.Client {
	if s.coverClient != nil {
		return s.coverClient
	}
	return defaultCoverClient
}

// downloadCover fetches sourceURL and returns the image bytes with the MIME
// type sniffed from them. Every failure the remote host causes comes back as
// ErrUpstreamHTTP or one of the ErrCover sentinels.
func (s *BookService) downloadCover(ctx context.Context, sourceURL string) ([]byte, string, error) {
	u, err := url.Parse(sourceURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, "", ErrCoverURLInvalid
	}
	host := u.Hostname()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrCoverURLInvalid, err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Librarium/1.0)")

	resp, err := s.coverHTTPClient().Do(req)
	if err != nil {
		return nil, "", classifyCoverTransportErr(ctx, host, err)
	}
	defer resp.Body.Close()

	slog.Debug("cover fetch response",
		"url", sourceURL,
		"status", resp.StatusCode,
		"content_type", resp.Header.Get("Content-Type"),
		"content_length", resp.Header.Get("Content-Length"),
	)

	if resp.StatusCode >= 400 {
		return nil, "", ErrUpstreamHTTP{StatusCode: resp.StatusCode}
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverBytes+1))
	if err != nil {
		// The client timeout covers the body too, so a host that stalls
		// mid-image lands here rather than on Do.
		return nil, "", classifyCoverTransportErr(ctx, host, err)
	}
	if len(data) > maxCoverBytes {
		return nil, "", ErrCoverTooLarge
	}

	// Trust the bytes, not the header. A login page or an error page served
	// with 200 used to be stored as image/jpeg and shown as a broken cover.
	mime := http.DetectContentType(data)
	if i := strings.IndexByte(mime, ';'); i >= 0 {
		mime = strings.TrimSpace(mime[:i])
	}
	if _, ok := allowedCoverTypes[mime]; !ok {
		return nil, "", fmt.Errorf("%w: %s sent %s (Content-Type %q)",
			ErrCoverNotImage, host, mime, resp.Header.Get("Content-Type"))
	}
	return data, mime, nil
}

// classifyCoverTransportErr sorts a failed request into a timeout or an
// unreachable host. A request the caller cancelled (the browser went away, the
// job was stopped) is neither, and keeps its own error.
func classifyCoverTransportErr(ctx context.Context, host string, err error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return fmt.Errorf("downloading cover: %w", ctx.Err())
	}
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
		return fmt.Errorf("%w: %s: %w", ErrCoverTimeout, host, err)
	}
	return fmt.Errorf("%w %s: %v", ErrCoverUnreachable, host, err)
}
