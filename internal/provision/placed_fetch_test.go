package provision

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// placedFixtureServer serves invented bytes over TLS; the returned fetcher
// trusts only this server's certificate, so no test reaches the network.
func placedFixtureServer(t *testing.T, handler http.Handler) (*httptest.Server, *PlacedFetcher) {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: placedFixturePool(t, srv), MinVersion: tls.VersionTLS12}}
	return srv, &PlacedFetcher{Transport: tr}
}

func TestPlacedFetcherReturnsBoundedHTTPSBytes(t *testing.T) {
	body := []byte("#!/bin/sh\necho placed\n")
	srv, f := placedFixtureServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hop" {
			http.Redirect(w, r, "/asset", http.StatusFound)
			return
		}
		w.Write(body)
	}))
	got, err := f.Fetch(context.Background(), srv.URL+"/hop", 1024)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(body) {
		t.Fatalf("bytes = %q", got)
	}
	if _, err := f.Fetch(context.Background(), srv.URL+"/asset", int64(len(body))-1); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("oversized body accepted: %v", err)
	}
}

func TestPlacedFetcherRefusesUnsafeLocations(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("downgraded")) }))
	t.Cleanup(plain.Close)
	hops := 0
	srv, f := placedFixtureServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/to-http":
			http.Redirect(w, r, plain.URL+"/x", http.StatusFound)
		case "/loop":
			hops++
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/missing":
			http.NotFound(w, r)
		case "/slow":
			<-r.Context().Done()
		default:
			w.Write([]byte("ok"))
		}
	}))
	cases := []struct {
		name, url, want string
	}{
		{"http scheme", plain.URL + "/x", "HTTPS"},
		{"redirect to http", srv.URL + "/to-http", "https"},
		{"too many redirects", srv.URL + "/loop", "redirect"},
		{"not found", srv.URL + "/missing", "404"},
		{"credentials in url", strings.Replace(srv.URL, "https://", "https://user:pw@", 1) + "/asset", "HTTPS"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.Fetch(context.Background(), tc.url, 1024)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Fetch(%s) = %v, want mention of %q", tc.url, err, tc.want)
			}
		})
	}
	if hops > 11 {
		t.Fatalf("followed %d redirects, want at most 10", hops)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := f.Fetch(ctx, srv.URL+"/slow", 1024)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancellation not honoured: %v", err)
	}
}

func TestDefaultPlacedFetcherIsProxyAwareAndBounded(t *testing.T) {
	f := DefaultPlacedFetcher()
	tr, ok := f.Transport.(*http.Transport)
	if !ok || tr.Proxy == nil {
		t.Fatalf("default transport %T is not proxy-aware", f.Transport)
	}
	if f.Timeout != 5*time.Minute {
		t.Fatalf("timeout = %v", f.Timeout)
	}
	if PlacedMaxRedirects != 10 {
		t.Fatalf("redirect bound = %d", PlacedMaxRedirects)
	}
}

// TestPlacedFetcherSharesOneBoundedProductionTransport (F26): every default
// fetcher, and a fetcher built with a nil transport, uses one shared
// production transport whose idle connections time out and are bounded, so
// repeated acquisitions retain neither connections nor transport goroutines;
// per-request cancellation and injected transports are unchanged.
func TestPlacedFetcherSharesOneBoundedProductionTransport(t *testing.T) {
	a, b := DefaultPlacedFetcher(), DefaultPlacedFetcher()
	if a.Transport != b.Transport {
		t.Fatal("default fetchers allocate separate transports")
	}
	tr, ok := a.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport %T", a.Transport)
	}
	if tr.IdleConnTimeout <= 0 || tr.MaxIdleConns <= 0 || tr.MaxIdleConnsPerHost <= 0 || tr.Proxy == nil {
		t.Fatalf("production transport is unbounded: idle %v max %d per-host %d proxy %v", tr.IdleConnTimeout, tr.MaxIdleConns, tr.MaxIdleConnsPerHost, tr.Proxy != nil)
	}
	if (&PlacedFetcher{}).transport() != a.Transport {
		t.Fatal("nil transport allocates a transport per fetch")
	}
	injected := &http.Transport{}
	if (&PlacedFetcher{Transport: injected}).transport() != injected {
		t.Fatal("injected transport replaced")
	}
}
