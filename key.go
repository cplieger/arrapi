package arrapi

import (
	"strings"

	"github.com/cplieger/go/core/masked"
)

// keyAlphabet is every byte that each encoder able to write the key into an answer
// (Go's net/url and encoding/json, .NET's Uri.EscapeDataString, WebUtility.UrlEncode and
// System.Text.Json) leaves as it is, and that no textsafe sanitizer writes or rewrites:
// so the key as sent is the only form those encoders write, and redaction
// (internal/transport) matches it byte for byte, before or after sanitizing alike.
const keyAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._-"

// ValidKey reports whether key has the form New takes: not empty, and only letters,
// digits, '.', '_' and '-'. A form can ask it before it saves a key.
func ValidKey(key masked.Secret) bool {
	text := key.Reveal()
	return text != "" && !strings.ContainsFunc(text, func(r rune) bool { return !strings.ContainsRune(keyAlphabet, r) })
}
