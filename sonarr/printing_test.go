package sonarr

import (
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/cplieger/go/core/masked/maskedtest"
)

// TestNoPrintingRendersTheKey prints the Client, alone and in exported and unexported
// fields, through every fmt verb and both slog handlers: fmt reaching the transport's
// unexported key field and slog's JSON handler marshalling a struct both find only the
// masked Secret.
func TestNoPrintingRendersTheKey(t *testing.T) {
	c, err := New(fakeBase, testKey)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	type holder struct{ Client *Client }
	type hidden struct{ client *Client }
	for name, v := range map[string]any{
		"client": c, "client value": *c, "holder": holder{c},
		"unexported field": hidden{c}, "unexported field pointer": &hidden{c},
	} {
		t.Run(name, func(t *testing.T) {
			var logs strings.Builder
			slog.New(slog.NewTextHandler(&logs, nil)).Info("m", "v", v)
			slog.New(slog.NewJSONHandler(&logs, nil)).Info("m", "v", v)
			for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d"} {
				if text := fmt.Sprintf(verb, v); maskedtest.Leak(text, testKeyText) {
					t.Errorf("%s renders the key: %s", verb, text)
				}
			}
			if maskedtest.Leak(logs.String(), testKeyText) {
				t.Errorf("slog renders the key: %s", logs.String())
			}
		})
	}
}
