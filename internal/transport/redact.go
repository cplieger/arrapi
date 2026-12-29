package transport

import (
	"strings"

	"github.com/cplieger/go/core/textsafe"
)

const cutMarker = "..."

// ContainsKey reports whether s holds the client's key as sent, the only form the
// encoders in play write it in (validate).
func (c *Client) ContainsKey(s string) bool { return strings.Contains(s, c.key.Reveal()) }

// Present is the bounded single-line presentation of server text, for an error, a
// Detection, Info or a log attribute: at most limit bytes, without the client's key.
func (c *Client) Present(s string, limit int) string {
	text, _ := textsafe.SanitizeSingleLineCapped(s, limit, cutMarker, c.key.Reveal())
	return text
}
