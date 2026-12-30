package radarr_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/radarr"
	"github.com/cplieger/go/core/masked"
)

func TestErrConfig(t *testing.T) {
	const address = "http://radarr.example"
	good := masked.NewSecret("test-key")
	both := []radarr.Option{radarr.WithHTTPClient(http.DefaultClient), radarr.WithProxy(http.ProxyFromEnvironment)}
	for name, tc := range map[string]struct {
		address string
		key     masked.Secret
		opts    []radarr.Option
	}{
		"address": {"radarr", good, nil},
		"key":     {address, masked.NewSecret(""), nil},
		"options": {address, good, both},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := radarr.New(tc.address, tc.key, tc.opts...); !errors.Is(err, arrapi.ErrConfig) {
				t.Errorf("New = %v, want an error that matches ErrConfig", err)
			}
			if _, err := radarr.Check(t.Context(), tc.address, tc.key, tc.opts...); !errors.Is(err, arrapi.ErrConfig) {
				t.Errorf("Check = %v, want an error that matches ErrConfig", err)
			}
		})
	}
	c, err := radarr.New(address, good)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.MovieByID(t.Context(), 0); err == nil || errors.Is(err, arrapi.ErrConfig) {
		t.Errorf("MovieByID of ID 0 = %v, want an error that does not match ErrConfig", err)
	}
}
