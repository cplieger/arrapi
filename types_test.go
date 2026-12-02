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
	var buf bytes.Buffer
	slog.New(slog.NewTextHandler(&buf, nil)).Info("probe", "key", arrapi.APIKey(keyText))
	got := buf.String()
	if strings.Contains(got, keyText) {
		t.Errorf("the record %q holds the key", got)
	}
	if !strings.Contains(got, redactionText) {
		t.Errorf("the record %q carries no redaction text", got)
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
