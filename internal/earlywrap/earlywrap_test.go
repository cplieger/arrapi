package earlywrap_test

import (
	"net/http"
	"testing"

	"github.com/cplieger/arrapi/v4/internal/earlywrap"
	"github.com/cplieger/arrapi/v4/radarr"
	"github.com/cplieger/arrapi/v4/sonarr"
	"github.com/cplieger/go/masked"
)

// TestNewAfterEarlierWrap: a program whose http.DefaultTransport was wrapped before
// httpclient initialized still gets a client from sonarr.New and radarr.New.
func TestNewAfterEarlierWrap(t *testing.T) {
	if _, ok := http.DefaultTransport.(earlywrap.Wrapper); !ok {
		t.Fatalf("http.DefaultTransport is %T, want the earlywrap.Wrapper its init set", http.DefaultTransport)
	}
	key := masked.NewSecret("abc123")
	t.Run("sonarr", func(t *testing.T) {
		c, err := sonarr.New("https://sonarr.test", key)
		if err != nil || c == nil {
			t.Fatalf("sonarr.New = %v, %v, want a client", c, err)
		}
		c.Close()
	})
	t.Run("radarr", func(t *testing.T) {
		c, err := radarr.New("https://radarr.test", key)
		if err != nil || c == nil {
			t.Fatalf("radarr.New = %v, %v, want a client", c, err)
		}
		c.Close()
	})
}
