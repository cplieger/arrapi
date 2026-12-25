package transport

import (
	"errors"
	"testing"

	"github.com/cplieger/go/masked"
)

func TestValidateRefusesUserinfo(t *testing.T) {
	if _, err := validate("https://u:p@host.example.com:8443/sonarr", masked.NewSecret("test-key")); !errors.Is(err, errBaseURLUserinfo) {
		t.Errorf("validate = %v, want errBaseURLUserinfo", err)
	}
}

func TestDropUserinfo(t *testing.T) {
	tests := map[string]string{
		"https://u:p@sonarr.example.com/sonarr": "https://sonarr.example.com/sonarr",
		"https://u@sonarr.example.com":          "https://sonarr.example.com",
		"https://sonarr.example.com/sonarr/":    "https://sonarr.example.com/sonarr/",
		"http://exa%mple.com":                   "",
		"":                                      "",
	}
	for in, want := range tests {
		if got := DropUserinfo(in); got != want {
			t.Errorf("DropUserinfo(%q) = %q, want %q", in, got, want)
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
