package transport

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/masked"
)

// refuseEveryHop makes the default policy refuse every hop with an untyped error, so
// the refusal arrapi builds is judged apart from httpclient's reasons.
func refuseEveryHop(t *testing.T) {
	t.Helper()
	stubRedirectPolicy(t, func(*http.Request, []*http.Request) error {
		return errors.New("refused by the stub policy")
	})
}

func stubRedirectPolicy(t *testing.T, check httpclient.CheckRedirect) {
	t.Helper()
	saved := redirectPolicy
	redirectPolicy = func(...httpclient.RedirectOption) httpclient.CheckRedirect { return check }
	t.Cleanup(func() { redirectPolicy = saved })
}

func TestRefusedUpgradeNamesTheHTTPSURL(t *testing.T) {
	tests := []struct {
		name     string
		basePath string
		location string
		url      string
	}{
		{"root base", "", "https://127.0.0.1:8443/api/v3/series", "https://127.0.0.1:8443"},
		{"base path kept", "/sonarr", "https://127.0.0.1:8443/sonarr/api/v3/series", "https://127.0.0.1:8443/sonarr"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			refuseEveryHop(t)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Application-Version", iv4)
				if r.URL.Path == tc.basePath+"/api" {
					_, _ = w.Write([]byte(`{}`))
					return
				}
				http.Redirect(w, r, tc.location, http.StatusMovedPermanently)
			}))
			t.Cleanup(srv.Close)
			c, err := New(srv.URL+tc.basePath+"/", masked.NewSecret("test-key"), Config{})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			t.Cleanup(c.Close)
			r := NewProbeRun()
			var out any
			c.Probe(t.Context(), r, "/api", "/api", &out)
			epoch, _ := r.Anchor()
			d := &Detection{Identity: Identity{App: "Sonarr", AppVersion: iv4}, Epoch: epoch}
			res := c.GetJSON(t.Context(), d, "/api/v3/series", MaxListBytes, &out)
			if res.Err == nil {
				t.Fatal("the upgrade was followed")
			}
			const want = "arrapi: /api/v3/series redirects to https on the same host: change the url to https, and check its port"
			if res.Err.Error() != want {
				t.Errorf("Error() = %q, want %q", res.Err.Error(), want)
			}
			refused, ok := errors.AsType[*arrapi.RedirectRefusedError](res.Err)
			if !ok {
				t.Fatalf("Err = %v, want a *arrapi.RedirectRefusedError reachable through errors.As", res.Err)
			}
			if refused.Reason != arrapi.RedirectHTTPSUpgrade {
				t.Errorf("Reason = %v, want %v", refused.Reason, arrapi.RedirectHTTPSUpgrade)
			}
			if refused.URL != tc.url {
				t.Errorf("URL = %q, want %q", refused.URL, tc.url)
			}
		})
	}
}

func TestRefusalThatIsNotAnUpgradeNamesTheTarget(t *testing.T) {
	refuseEveryHop(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Application-Version", iv4)
		if r.URL.Path == "/api" {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		http.Redirect(w, r, "/elsewhere?apikey=x", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL, masked.NewSecret("test-key"), Config{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(c.Close)
	r := NewProbeRun()
	var out any
	c.Probe(t.Context(), r, "/api", "/api", &out)
	epoch, _ := r.Anchor()
	d := &Detection{Identity: Identity{App: "Sonarr", AppVersion: iv4}, Epoch: epoch}
	res := c.GetJSON(t.Context(), d, "/api/v3/series", MaxListBytes, &out)
	const want = "arrapi: /api/v3/series redirect to another address refused"
	if res.Err == nil || res.Err.Error() != want {
		t.Errorf("Err = %v, want %q", res.Err, want)
	}
	if refused, ok := errors.AsType[*arrapi.RedirectRefusedError](res.Err); !ok || refused.Reason != arrapi.RedirectOtherOrigin || refused.Origin != srv.URL {
		t.Errorf("Err = %#v, want a *arrapi.RedirectRefusedError for %v that names %s", refused, arrapi.RedirectOtherOrigin, srv.URL)
	}
}

func TestPolicyUseLastResponseIsTheAnswer(t *testing.T) {
	stubRedirectPolicy(t, func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Application-Version", iv4)
		if r.URL.Path == "/api" {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL, masked.NewSecret("test-key"), Config{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(c.Close)
	r := NewProbeRun()
	var out any
	c.Probe(t.Context(), r, "/api", "/api", &out)
	epoch, _ := r.Anchor()
	d := &Detection{Identity: Identity{App: "Sonarr", AppVersion: iv4}, Epoch: epoch}
	res := c.GetJSON(t.Context(), d, "/api/v3/series", MaxListBytes, &out)
	se, ok := errors.AsType[*arrapi.StatusError](res.Err)
	if res.Verdict != VerdictStatus || !ok || se.Code != http.StatusFound {
		t.Errorf("result = (%v, %v), want the 302 itself as a *StatusError", res.Verdict, res.Err)
	}
}

// TestDefaultClientRefusesDowngrade is the converse pin of the exact-origin rule, true
// of the same-host policy as well (httpclient names it RedirectDowngrade there and
// RedirectOtherOrigin under WithSameOrigin): an https base redirected to http on its
// own host is refused before the http origin is dialled. It is internal so the default
// client can trust the test server's certificate.
func TestDefaultClientRefusesDowngrade(t *testing.T) {
	var plainHits atomic.Int32
	plain := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { plainHits.Add(1) }))
	t.Cleanup(plain.Close)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Application-Version", iv4)
		if r.URL.Path == "/api" {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		http.Redirect(w, r, plain.URL+"/api/v3/series", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	pool := pooledTransport(nil)
	pool.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
	c, err := New(srv.URL, masked.NewSecret("test-key"), Config{HTTPClient: &http.Client{Transport: pool}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(c.Close)
	r := NewProbeRun()
	var out any
	if _, res := c.Probe(t.Context(), r, "/api", "/api", &out); res.Err != nil {
		t.Fatalf("probe over https: %v", res.Err)
	}
	epoch, _ := r.Anchor()
	d := &Detection{Identity: Identity{App: "Sonarr", AppVersion: iv4}, Epoch: epoch}
	res := c.GetJSON(t.Context(), d, "/api/v3/series", MaxListBytes, &out)
	if res.Err == nil {
		t.Fatal("the downgrade was followed")
	}
	if _, ok := errors.AsType[*arrapi.RedirectRefusedError](res.Err); !ok {
		t.Errorf("Err = %v, want arrapi's refusal reachable through errors.As", res.Err)
	}
	if n := plainHits.Load(); n != 0 {
		t.Errorf("the http origin received %d requests, want none", n)
	}
}

func TestASCIILower(t *testing.T) {
	if got, want := asciiLower("@AZ[`az{\u00c9"), "@az[`az{\u00c9"; got != want {
		t.Errorf("asciiLower = %q, want %q", got, want)
	}
}
