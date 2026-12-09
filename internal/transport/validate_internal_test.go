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
