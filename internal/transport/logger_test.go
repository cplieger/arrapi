package transport_test

import (
	"io"
	"log/slog"
	"testing"

	"github.com/cplieger/arrapi/v4/internal/transport"
)

func TestConfigLog(t *testing.T) {
	own, later := slog.New(slog.NewTextHandler(io.Discard, nil)), slog.New(slog.NewTextHandler(io.Discard, nil))
	first := slog.Default()
	t.Cleanup(func() { slog.SetDefault(first) })
	logOf := func(l *slog.Logger) *slog.Logger {
		slog.SetDefault(first)
		c, err := transport.New("http://sonarr:8989", testKey, transport.Config{Logger: l})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		defer c.Close()
		slog.SetDefault(later)
		cfg := c.Config()
		return cfg.Log()
	}
	if got := logOf(own); got != own {
		t.Errorf("Log() = %p, want the logger given, %p", got, own)
	}
	if got := logOf(nil); got != later {
		t.Errorf("Log() = %p, want the default set after New, %p", got, later)
	}
}
