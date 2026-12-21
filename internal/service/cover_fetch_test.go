// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725 (Adaléa)

package service

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// pngHeader is enough of a PNG for http.DetectContentType to call it one.
var pngHeader = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00")

func serve(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func TestDownloadCoverSniffsTheBytes(t *testing.T) {
	// A PNG served as image/jpeg is stored as what it is.
	srv := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(pngHeader)
	})
	data, mime, err := (&BookService{}).downloadCover(context.Background(), srv.URL+"/cover.jpg")
	if err != nil {
		t.Fatalf("downloadCover: %v", err)
	}
	if mime != "image/png" {
		t.Errorf("mime = %q, want image/png", mime)
	}
	if !bytes.Equal(data, pngHeader) {
		t.Errorf("data = %q, want the PNG bytes", data)
	}
}

func TestDownloadCoverFailures(t *testing.T) {
	// A listener that's closed again leaves a port nothing answers on.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refusedURL := "http://" + ln.Addr().String() + "/cover.jpg"
	_ = ln.Close()

	// The DNS case can't rely on the network, so the dialer fails the way a
	// resolver does for a host that doesn't exist.
	noSuchHost := &http.Client{Transport: &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return nil, &net.OpError{Op: "dial", Net: "tcp",
				Err: &net.DNSError{Err: "no such host", Name: "covers.example", IsNotFound: true}}
		},
	}}

	cases := []struct {
		name    string
		url     func() string
		client  *http.Client
		wantErr error
	}{
		{
			name:    "not http",
			url:     func() string { return "ftp://covers.example/cover.jpg" },
			wantErr: ErrCoverURLInvalid,
		},
		{
			name:    "no host",
			url:     func() string { return "http:///cover.jpg" },
			wantErr: ErrCoverURLInvalid,
		},
		{
			name:    "unknown host",
			url:     func() string { return "http://covers.example/cover.jpg" },
			client:  noSuchHost,
			wantErr: ErrCoverUnreachable,
		},
		{
			name:    "connection refused",
			url:     func() string { return refusedURL },
			wantErr: ErrCoverUnreachable,
		},
		{
			name: "html served as a jpeg",
			url: func() string {
				return serve(t, func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "image/jpeg")
					_, _ = w.Write([]byte("<!DOCTYPE html><html><body>Sign in</body></html>"))
				}).URL
			},
			wantErr: ErrCoverNotImage,
		},
		{
			name: "svg",
			url: func() string {
				return serve(t, func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "image/svg+xml")
					_, _ = w.Write([]byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"></svg>`))
				}).URL
			},
			wantErr: ErrCoverNotImage,
		},
		{
			name: "empty body",
			url: func() string {
				return serve(t, func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusOK)
				}).URL
			},
			wantErr: ErrCoverNotImage,
		},
		{
			name: "over 10 MB",
			url: func() string {
				return serve(t, func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "image/png")
					_, _ = w.Write(pngHeader)
					_, _ = w.Write(make([]byte, maxCoverBytes))
				}).URL
			},
			wantErr: ErrCoverTooLarge,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := &BookService{coverClient: c.client}
			_, _, err := s.downloadCover(context.Background(), c.url())
			if !errors.Is(err, c.wantErr) {
				t.Fatalf("err = %v, want %v", err, c.wantErr)
			}
		})
	}
}

func TestDownloadCoverTimeoutAfterTLS(t *testing.T) {
	for _, tc := range []struct {
		name         string
		startedBody  bool
		callerBudget bool
	}{
		{name: "waiting for headers"},
		{name: "reading body", startedBody: true},
		{name: "caller deadline while reading body", startedBody: true, callerBudget: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			phaseReached := make(chan struct{})
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.startedBody {
					w.Header().Set("Content-Type", "image/png")
					_, _ = w.Write(pngHeader)
					w.(http.Flusher).Flush()
				}
				close(phaseReached)
				select {
				case <-r.Context().Done():
				case <-time.After(5 * time.Second):
				}
			}))
			defer srv.Close()

			client := srv.Client()
			const testBudget = 350 * time.Millisecond
			ctx := context.Background()
			if tc.callerBudget {
				client.Timeout = coverFetchTimeout
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, testBudget)
				defer cancel()
			} else {
				client.Timeout = testBudget
			}
			_, _, err := (&BookService{coverClient: client}).downloadCover(ctx, srv.URL)
			select {
			case <-phaseReached:
			default:
				t.Fatal("request timed out before reaching the TLS server's test phase")
			}
			if !errors.Is(err, ErrCoverTimeout) || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("error = %v, want cover timeout wrapping the deadline", err)
			}
		})
	}
}

func TestDownloadCoverUpstreamStatus(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "gone", http.StatusNotFound)
	})
	_, _, err := (&BookService{}).downloadCover(context.Background(), srv.URL)
	var upstream ErrUpstreamHTTP
	if !errors.As(err, &upstream) || upstream.StatusCode != http.StatusNotFound {
		t.Fatalf("err = %v, want ErrUpstreamHTTP{404}", err)
	}
}

// A caller that went away isn't the host's fault, so it mustn't come back as
// a timeout or an unreachable host.
func TestDownloadCoverCallerCancelled(t *testing.T) {
	started := make(chan struct{})
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-started:
			cancel()
		case <-ctx.Done():
		}
	}()
	_, _, err := (&BookService{}).downloadCover(ctx, srv.URL)
	if err == nil || errors.Is(err, ErrCoverTimeout) || errors.Is(err, ErrCoverUnreachable) {
		t.Fatalf("err = %v, want a plain cancellation", err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want it to wrap context.Canceled", err)
	}
}
