package earlywrap_test

import (
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cplieger/arrapi/v4/internal/earlywrap"
	"github.com/cplieger/arrapi/v4/radarr"
	"github.com/cplieger/arrapi/v4/sonarr"
	"github.com/cplieger/go/core/masked"
)

// TestNewAfterEarlierWrap: a program whose http.DefaultTransport was wrapped before
// httpclient initialized still gets a client from sonarr.New and radarr.New, and
// turning verification off on the wrapped global leaves arrapi's TLS checks on.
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
	t.Run("retuned global keeps verification", func(t *testing.T) {
		global, ok := http.DefaultTransport.(earlywrap.Wrapper).Next.(*http.Transport)
		if !ok {
			t.Fatalf("earlywrap.Wrapper.Next is %T, want *http.Transport", http.DefaultTransport.(earlywrap.Wrapper).Next)
		}
		saved := global.TLSClientConfig
		global.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
		t.Cleanup(func() { global.TLSClientConfig = saved })
		srv := httptest.NewUnstartedServer(http.NotFoundHandler())
		srv.Config.ErrorLog = log.New(io.Discard, "", 0)
		srv.StartTLS()
		t.Cleanup(srv.Close)
		for name, check := range map[string]func() error{
			"sonarr": func() error { _, err := sonarr.Check(t.Context(), srv.URL, key); return err },
			"radarr": func() error { _, err := radarr.Check(t.Context(), srv.URL, key); return err },
		} {
			err := check()
			if _, ok := errors.AsType[*tls.CertificateVerificationError](err); !ok {
				t.Errorf("%s.Check against an untrusted certificate = %v, want a *tls.CertificateVerificationError", name, err)
			}
		}
	})
}
