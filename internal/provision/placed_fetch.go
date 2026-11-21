package provision

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/darkquasar/patronus/internal/pins"
)

// PlacedMaxRedirects bounds the redirect chain a placed download may follow
// (IM-15); every hop must stay on HTTPS.
const PlacedMaxRedirects = 10

// PlacedFetchTimeout bounds one placed download end to end.
const PlacedFetchTimeout = 5 * time.Minute

// Fetcher downloads at most limit bytes from an HTTPS location. PlacedFetcher
// is the production implementation; tests inject doubles that record calls.
type Fetcher interface {
	Fetch(ctx context.Context, location string, limit int64) ([]byte, error)
}

// PlacedFetcher is the hardened HTTPS client for placed origins and attestation
// bundles: HTTPS only, redirects bounded and kept on HTTPS, a finite timeout,
// the host proxy configuration when Transport is nil, context cancellation and
// a byte bound read before anything is hashed. It never follows a downgrade.
type PlacedFetcher struct {
	Transport http.RoundTripper // nil: a proxy-aware transport from the environment
	Timeout   time.Duration     // zero: PlacedFetchTimeout
}

var _ Fetcher = (*PlacedFetcher)(nil)

// Production transport bounds: idle connections are closed after
// PlacedIdleConnTimeout and capped so repeated acquisitions retain neither
// connections nor their goroutines.
const (
	PlacedIdleConnTimeout     = 90 * time.Second
	PlacedMaxIdleConns        = 16
	PlacedMaxIdleConnsPerHost = 4
)

var (
	placedTransportOnce sync.Once
	placedTransport     *http.Transport
)

// sharedPlacedTransport is the one proxy-aware production transport every
// default fetcher (and every fetcher without an injected transport) uses.
func sharedPlacedTransport() *http.Transport {
	placedTransportOnce.Do(func() {
		placedTransport = &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			IdleConnTimeout:       PlacedIdleConnTimeout,
			MaxIdleConns:          PlacedMaxIdleConns,
			MaxIdleConnsPerHost:   PlacedMaxIdleConnsPerHost,
			TLSHandshakeTimeout:   30 * time.Second,
			ExpectContinueTimeout: time.Second,
			ForceAttemptHTTP2:     true,
		}
	})
	return placedTransport
}

// DefaultPlacedFetcher returns the production fetcher: the shared bounded
// proxy-aware transport, five-minute timeout.
func DefaultPlacedFetcher() *PlacedFetcher {
	return &PlacedFetcher{Transport: sharedPlacedTransport(), Timeout: PlacedFetchTimeout}
}

// transport is the round tripper a fetch uses: the injected one, else the
// shared production transport.
func (f *PlacedFetcher) transport() http.RoundTripper {
	if f.Transport != nil {
		return f.Transport
	}
	return sharedPlacedTransport()
}

// Fetch GETs location and returns its body, refusing any non-HTTPS location
// or redirect target, more than PlacedMaxRedirects hops, a non-200 status or
// a body longer than limit.
func (f *PlacedFetcher) Fetch(ctx context.Context, location string, limit int64) ([]byte, error) {
	return f.FetchWithHeader(ctx, location, nil, limit)
}

// FetchWithHeader is Fetch with request headers (the authoring resolver sends
// the GitHub API accept header and an optional token); the same policy applies.
func (f *PlacedFetcher) FetchWithHeader(ctx context.Context, location string, header http.Header, limit int64) ([]byte, error) {
	if err := pins.ValidLocation(location); err != nil {
		return nil, fmt.Errorf("fetch: %w (HTTPS only)", err)
	}
	if limit <= 0 {
		return nil, errors.New("fetch: byte limit must be positive")
	}
	transport := f.transport()
	timeout := f.Timeout
	if timeout <= 0 {
		timeout = PlacedFetchTimeout
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= PlacedMaxRedirects {
				return fmt.Errorf("stopped after %d redirects", PlacedMaxRedirects)
			}
			if err := pins.ValidLocation(req.URL.String()); err != nil {
				return fmt.Errorf("redirect to %q refused: only https locations are followed", req.URL.Redacted())
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", location, err)
	}
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("fetch %s: %w", location, ctxErr)
		}
		return nil, fmt.Errorf("fetch %s: %w", location, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: status %s", location, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("fetch %s: %w", location, ctxErr)
		}
		return nil, fmt.Errorf("fetch %s: %w", location, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("fetch %s: byte limit %d exceeded", location, limit)
	}
	return data, nil
}
