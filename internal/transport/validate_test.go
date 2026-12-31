package transport_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/arrapi/v4/internal/transport"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/httpclient/v2"
)

func TestNewValidation(t *testing.T) {
	tests := []struct {
		name string
		url  string
		key  masked.Secret
		want string // the reason of a refused URL, the text of a refused key, "" when valid
	}{
		{"valid http", "http://sonarr:8989", testKey, ""},
		{"valid https", "https://radarr.example.com", testKey, ""},
		{"trailing slash", "http://sonarr:8989/", testKey, ""},
		{"reverse-proxy subpath", "https://host.example.com/sonarr", testKey, ""},
		{"user info", "https://user:pass@host.example.com", testKey, "user_info"},
		{"user name only", "https://user@host.example.com", testKey, "user_info"},
		{"empty user info", "https://@host.example.com", testKey, "user_info"},
		{"missing scheme", "sonarr:8989", testKey, "scheme"},
		{"relative", "/sonarr", testKey, "malformed"},
		{"empty", "", testKey, "malformed"},
		{"ftp scheme", "ftp://sonarr:8989", testKey, "scheme"},
		{"malformed escape", "http://exa%mple.com", testKey, "malformed"},
		{"no host", "http:///series", testKey, "malformed"},
		{"port only", "http://:8989", testKey, "host"},
		{"user info and port only", "http://user:pass@:8989/sonarr", testKey, "user_info"},
		{"query", "http://sonarr:8989/api?x=1", testKey, "query"},
		{"empty query", "http://sonarr:8989/api?", testKey, "query"},
		{"fragment", "http://sonarr:8989/#frag", testKey, "query"},
		{"empty fragment", "http://sonarr:8989/#", testKey, "query"},
		{"empty key", "http://sonarr:8989", masked.NewSecret(""), "arrapi: key is empty"},
		{"whitespace key", "http://sonarr:8989", masked.NewSecret(" \t "), "arrapi: key is empty"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := transport.New(tc.url, tc.key, transport.Config{})
			if tc.want == "" {
				if err != nil {
					t.Fatalf("New: %v", err)
				}
				c.Close()
				return
			}
			if err == nil {
				t.Fatalf("New succeeded, want %q", tc.want)
			}
			got := err.Error()
			if e, ok := errors.AsType[*httpclient.BaseURLError](err); ok {
				got = string(e.Reason)
			}
			if got != tc.want || !errors.Is(err, arrapi.ErrConfig) {
				t.Errorf("New error = %v, want %q and ErrConfig", err, tc.want)
			}
		})
	}
}

// keptByEveryEncoder reports whether every encoder that can write the key into an
// answer leaves b as it is: Go's url.QueryEscape, url.PathEscape and encoding/json,
// and .NET's Uri.EscapeDataString (dotnet/runtime UriHelper.cs, Unreserved),
// WebUtility.UrlEncode (WebUtility.cs, s_safeUrlChars) and System.Text.Json's default
// encoder (printable ASCII but " & ' + < > ` and \, DefaultJavaScriptEncoder.cs).
func keptByEveryEncoder(b byte) bool {
	const unreserved = "-.0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ_abcdefghijklmnopqrstuvwxyz~"
	const safeURLChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_.!*()"
	s := string([]byte{b})
	js, err := json.Marshal(s)
	return err == nil && string(js) == `"`+s+`"` &&
		url.QueryEscape(s) == s && url.PathEscape(s) == s &&
		strings.IndexByte(unreserved, b) >= 0 && strings.IndexByte(safeURLChars, b) >= 0 &&
		b >= 0x20 && b <= 0x7e && strings.IndexByte("\"&'+<>`\\", b) < 0
}

// TestNewAcceptsOnlyAKeyEveryEncoderKeeps: a key holding a byte some encoder rewrites
// is refused, so the key as sent is the only form the encoders in play write it in.
// The refusal is a fixed sentence that renders no key text.
func TestNewAcceptsOnlyAKeyEveryEncoderKeeps(t *testing.T) {
	const refusal = "arrapi: key may hold only letters, digits, '.', '_' and '-'"
	for b := range 256 {
		key := masked.NewSecret("k" + string([]byte{byte(b)}) + "y")
		c, err := transport.New("http://sonarr:8989", key, transport.Config{})
		switch {
		case keptByEveryEncoder(byte(b)) && err != nil:
			t.Errorf("byte %#02x: New = %v, want the key accepted", b, err)
		case !keptByEveryEncoder(byte(b)) && (err == nil || err.Error() != refusal):
			t.Errorf("byte %#02x: New = %v, want %q", b, err, refusal)
		}
		if err == nil {
			c.Close()
		}
	}
	// Sonarr and Radarr write the key as Guid.NewGuid().ToString().Replace("-", ""),
	// 32 lowercase hex digits (NzbDrone.Core/Configuration/ConfigFileProvider.cs).
	c, err := transport.New("http://sonarr:8989", masked.NewSecret("0123456789abcdef0123456789abcdef"), transport.Config{}) // gitleaks:allow (fake key)
	if err != nil {
		t.Fatalf("New refused a provider-format key: %v", err)
	}
	c.Close()
	for _, key := range []string{"k ey", "k/ey", "k+ey", "k%2Fey", "k~ey", "kéy"} {
		_, err := transport.New("http://sonarr:8989", masked.NewSecret(key), transport.Config{})
		if err == nil || err.Error() != refusal {
			t.Errorf("New(%q) = %v, want %q", key, err, refusal)
		}
		assertChainClean(t, err, key)
	}
}

func TestNewErrorNeverRendersURLOrKey(t *testing.T) {
	const secret = "pw-9c1e" // gitleaks:allow (fake password, redaction test fixture)
	tests := []struct {
		name    string
		url     string
		secrets []string
	}{
		{"key in the query", "https://sonarr.example.com/?apikey=" + testKeyText, []string{testKeyText, "sonarr.example.com"}},
		{"password in malformed user info", "https://u:" + secret + "@exa mple", []string{secret, "exa mple"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := transport.New(tc.url, testKey, transport.Config{})
			if err == nil {
				t.Fatal("New succeeded, want a validation error")
			}
			assertChainClean(t, err, tc.secrets...)
		})
	}
}

// TestNewRefusesUserinfoWithoutRenderingIt: the refusal fires at start-up, where a
// rendered password would land in a log, so no rendering of it may carry one.
func TestNewRefusesUserinfoWithoutRenderingIt(t *testing.T) {
	const password = "zq7-correct-horse" // gitleaks:allow (fake password, redaction test fixture)
	c, err := transport.New("https://u:"+password+"@host.example.com:8443/sonarr", testKey, transport.Config{})
	if err == nil {
		t.Fatal("New succeeded for a base URL carrying user info")
	}
	if c != nil {
		t.Error("New returned a client beside its error")
	}
	assertNoNeedle(t, "%v", fmt.Sprintf("%v", err), password, "host.example.com")
	assertChainClean(t, err, password, "host.example.com")
}

func TestBaseURLIsTheServersOwn(t *testing.T) {
	for in, want := range map[string]string{
		"https://host.example.com/sonarr/":              "https://host.example.com/sonarr",
		"http://sonarr:8989/settings/general":           "http://sonarr:8989",
		"http://sonarr:8989/settings/general/":          "http://sonarr:8989",
		"https://host.example.com/sonarr/system/status": "https://host.example.com/sonarr",
		"http://host.example.com/settings":              "http://host.example.com/settings",
		"http://host.example.com/system/sonarr":         "http://host.example.com/system/sonarr",
		"http://sonarr:8989/series/example-show":        "http://sonarr:8989/series/example-show",
		"http://settings/general":                       "http://settings/general",
	} {
		c, err := transport.New(in, testKey, transport.Config{})
		if err != nil {
			t.Fatalf("New(%q): %v", in, err)
		}
		defer c.Close()
		if got := c.BaseURL(); got != want {
			t.Errorf("New(%q) uses %q, want %q", in, got, want)
		}
	}
}

// The pages of two words and more in Sonarr's and Radarr's AppRoutes.tsx, but for the
// ones that name a series or a movie.
func TestNewDropsEachPageOfTheServersOwn(t *testing.T) {
	for _, page := range []string{
		"add/new", "add/import", "add/import/7", "add/discover",
		"activity/history", "activity/queue", "activity/blocklist",
		"wanted/missing", "wanted/cutoffunmet",
		"settings/mediamanagement", "settings/profiles", "settings/quality", "settings/customformats",
		"settings/indexers", "settings/downloadclients", "settings/importlists", "settings/connect",
		"settings/metadata", "settings/metadatasource", "settings/tags", "settings/general", "settings/ui",
		"system/status", "system/tasks", "system/backup", "system/backups", "system/updates", "system/events",
		"system/logs/files", "system/logs/files/update",
	} {
		c, err := transport.New("https://host.example.com/arr/"+page, testKey, transport.Config{})
		if err != nil {
			t.Fatalf("New(.../%s): %v", page, err)
		}
		defer c.Close()
		if got := c.BaseURL(); got != "https://host.example.com/arr" {
			t.Errorf("New(.../arr/%s) uses %q, want https://host.example.com/arr", page, got)
		}
	}
}
