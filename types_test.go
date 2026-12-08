package arrapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/cplieger/arrapi/v3"
)

// keyText is the plaintext every printing test below must never see rendered, and
// redactionText is what masked renders in its place.
const (
	keyText       = "abc123" // gitleaks:allow (fake key, redaction test fixture)
	redactionText = "[redacted]"
)

func TestAPIKeyRendersTheRedactionTextForEveryVerb(t *testing.T) {
	key := arrapi.APIKey(keyText)
	holder := struct {
		Key  arrapi.APIKey
		Name string
	}{Key: key, Name: "sonarr"}

	for _, verb := range []string{"v", "+v", "#v", "s", "q", "x", "X", "d"} {
		format := "%" + verb // built here so go vet's printf check does not read the verb
		t.Run(verb, func(t *testing.T) {
			for name, got := range map[string]string{
				"the key alone":   fmt.Sprintf(format, key),
				"a struct holder": fmt.Sprintf(format, holder),
				"a pointer":       fmt.Sprintf(format, &holder),
				"a slice":         fmt.Sprintf(format, []arrapi.APIKey{key}),
				"a map":           fmt.Sprintf(format, map[string]arrapi.APIKey{"sonarr": key}),
			} {
				if strings.Contains(got, keyText) {
					t.Errorf("%s rendered %q, which holds the key", name, got)
				}
				if !strings.Contains(got, redactionText) {
					t.Errorf("%s rendered %q, want the redaction text", name, got)
				}
			}
		})
	}
}

func TestAPIKeyPrintingMethodsRedact(t *testing.T) {
	key := arrapi.APIKey(keyText)
	for name, got := range map[string]string{
		"String":   key.String(),
		"GoString": key.GoString(),
	} {
		if got != redactionText {
			t.Errorf("%s returned %q, want %q", name, got, redactionText)
		}
	}
	for name, got := range map[string]string{
		"String of the empty key":   arrapi.APIKey("").String(),
		"GoString of the empty key": arrapi.APIKey("").GoString(),
		"print of the empty key":    fmt.Sprintf("%v", arrapi.APIKey("")),
	} {
		if got != "" {
			t.Errorf("%s returned %q, want the empty string", name, got)
		}
	}
}

func TestAPIKeyLogsTheRedactionText(t *testing.T) {
	key := arrapi.APIKey(keyText)
	text := func(b *bytes.Buffer) *slog.Logger { return slog.New(slog.NewTextHandler(b, nil)) }
	for name, log := range map[string]func(*bytes.Buffer){
		"the key, text handler":  func(b *bytes.Buffer) { text(b).Info("probe", "key", key) },
		"the key, JSON handler":  func(b *bytes.Buffer) { slog.New(slog.NewJSONHandler(b, nil)).Info("probe", "key", key) },
		"a struct, text handler": func(b *bytes.Buffer) { text(b).Info("probe", "holder", struct{ Key arrapi.APIKey }{Key: key}) },
	} {
		var buf bytes.Buffer
		log(&buf)
		got := buf.String()
		if strings.Contains(got, keyText) {
			t.Errorf("%s: the record %q holds the key", name, got)
		}
		if !strings.Contains(got, redactionText) {
			t.Errorf("%s: the record %q carries no redaction text", name, got)
		}
	}
}

// TestAPIKeyRoutesThatCarryTheKey pins the two routes the APIKey godoc names as
// carrying the key, so the documentation and the behaviour cannot drift apart.
func TestAPIKeyRoutesThatCarryTheKey(t *testing.T) {
	key := arrapi.APIKey(keyText)
	type unexported struct{ key arrapi.APIKey }
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("probe", "holder", struct{ Key arrapi.APIKey }{Key: key})
	for name, got := range map[string]string{
		"an unexported field through %v":  fmt.Sprintf("%v", unexported{key: key}),
		"an unexported field through %+v": fmt.Sprintf("%+v", unexported{key: key}),
		"a struct through slog's JSON":    buf.String(),
	} {
		if !strings.Contains(got, keyText) {
			t.Errorf("%s rendered %q without the key: update the APIKey godoc, README and docs", name, got)
		}
	}
}

// TestAPIKeyMarshalledFormIsTheKeyItself pins what json.Marshal writes for an APIKey:
// the printing methods must leave it byte for byte as the bare string type encodes it,
// and no MarshalJSON may be added.
func TestAPIKeyMarshalledFormIsTheKeyItself(t *testing.T) {
	got, err := json.Marshal(arrapi.APIKey(keyText))
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if want := []byte(`"` + keyText + `"`); !bytes.Equal(got, want) {
		t.Errorf("Marshal wrote %s, want %s", got, want)
	}
	var back arrapi.APIKey
	if err := json.Unmarshal(got, &back); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if string(back) != keyText {
		t.Errorf("Unmarshal yielded %q, want the key", string(back))
	}
}
