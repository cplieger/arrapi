package arrapi_test

import (
	"testing"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/go/core/masked"
)

func TestValidKey(t *testing.T) {
	for key, want := range map[string]bool{
		"test-key":     true,
		"A.b_9-":       true,
		"":             false,
		" ":            false,
		"test-key ":    false,
		"my+key":       false,
		"test\nkey":    false,
		"clé":          false,
		"test-key\xff": false,
	} {
		if got := arrapi.ValidKey(masked.NewSecret(key)); got != want {
			t.Errorf("ValidKey(%q) = %v, want %v", key, got, want)
		}
	}
}
