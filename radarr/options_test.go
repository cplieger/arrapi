package radarr

import (
	"log/slog"
	"net/http"
	"testing"
	"time"
)

func TestOptionsReachTheConfig(t *testing.T) {
	hc := &http.Client{}
	logger := slog.New(slog.DiscardHandler)
	c, err := New(fakeBase, testKey,
		WithHTTPClient(hc), WithMaxAttempts(5), WithBaseDelay(3*time.Second),
		WithTimeout(7*time.Second), WithLogger(logger))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(c.Close)
	cfg := c.t.Config()
	if cfg.HTTPClient != hc || cfg.Logger != logger || cfg.MaxAttempts != 5 ||
		cfg.BaseDelay != 3*time.Second || cfg.Timeout != 7*time.Second {
		t.Errorf("Config = %+v, want every option applied", cfg)
	}
}

func TestOptionsNilAndNonPositiveKeepDefaults(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	hc := &http.Client{}
	c, err := New(fakeBase, testKey,
		WithHTTPClient(hc), WithHTTPClient(nil), WithLogger(logger), WithLogger(nil),
		WithMaxAttempts(0), WithBaseDelay(-time.Second), WithTimeout(0))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(c.Close)
	cfg := c.t.Config()
	if cfg.HTTPClient != hc || cfg.Logger != logger {
		t.Errorf("a nil HTTP client or logger replaced the one set before it: %+v", cfg)
	}
	if cfg.MaxAttempts != 3 || cfg.BaseDelay != time.Second || cfg.Timeout != 120*time.Second {
		t.Errorf("Config = %+v, want the defaults 3, 1s and 120s", cfg)
	}
}

// TestNilOptionIsSkipped: a caller that builds its option slice conditionally can hold
// a nil Option, which New and Check skip instead of panicking on.
func TestNilOptionIsSkipped(t *testing.T) {
	hc := &http.Client{Transport: newFake().radarr(vRadarr)}
	t.Run("New", func(t *testing.T) {
		c, err := New(fakeBase, testKey, WithHTTPClient(hc), nil, WithMaxAttempts(5))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		t.Cleanup(c.Close)
		if cfg := c.t.Config(); cfg.HTTPClient != hc || cfg.MaxAttempts != 5 {
			t.Errorf("Config = %+v, want the options either side of the nil one applied", cfg)
		}
	})
	t.Run("Check", func(t *testing.T) {
		info, err := Check(t.Context(), fakeBase, testKey, WithHTTPClient(hc), nil, WithLogger(slog.New(slog.DiscardHandler)))
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if info.Version != vRadarr {
			t.Errorf("Info.Version = %q, want %q", info.Version, vRadarr)
		}
	})
}
