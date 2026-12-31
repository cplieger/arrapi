package transport

import (
	"errors"
	"testing"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/httpclient/v2"
)

func TestValidateRefusesUserinfo(t *testing.T) {
	if _, err := validate("https://u:p@host.example.com:8443/sonarr", masked.NewSecret("test-key")); reasonOf(err) != httpclient.BaseURLUserInfo || !errors.Is(err, arrapi.ErrConfig) {
		t.Errorf("validate = %v, want the reason user_info and ErrConfig", err)
	}
}

func TestLinkBase(t *testing.T) {
	tests := map[string]string{
		"https://u:p@sonarr.example.com/sonarr":                  "https://sonarr.example.com/sonarr",
		"https://u@sonarr.example.com":                           "https://sonarr.example.com",
		"https://sonarr.example.com/sonarr/":                     "https://sonarr.example.com/sonarr/",
		"https://u:p@sonarr.example.com/sonarr/settings/general": "https://sonarr.example.com/sonarr",
		"http://exa%mple.com":                                    "",
		"":                                                       "",
	}
	for in, want := range tests {
		if got := LinkBase(in); got != want {
			t.Errorf("LinkBase(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsKeyInvalid(t *testing.T) {
	for key, want := range map[string]bool{"": true, " ": true, "a+b": true, "ok-key": false} {
		_, err := validate("http://sonarr:8989", masked.NewSecret(key))
		if got := IsKeyInvalid(err); got != want {
			t.Errorf("IsKeyInvalid(validate(key %q) = %v) = %v, want %v", key, err, got, want)
		}
	}
	if _, err := validate("ftp://sonarr", masked.NewSecret("ok-key")); IsKeyInvalid(err) {
		t.Errorf("IsKeyInvalid(%v) = true for a URL refusal", err)
	}
}

func reasonOf(err error) httpclient.BaseURLReason {
	if e, ok := errors.AsType[*httpclient.BaseURLError](err); ok {
		return e.Reason
	}
	return ""
}
