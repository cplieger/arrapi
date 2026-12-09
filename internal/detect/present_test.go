package detect

import (
	"testing"

	"github.com/cplieger/arrapi/v4/internal/transport"
)

// TestPresentKeepsAnAdmittedVersion pins that presentation leaves a server version as
// it is, over the shapes ParseAppVersion admits: two to four groups of one to nine
// digits. The detected version reaches the log through present, so the record must
// carry the version the server sent.
func TestPresentKeepsAnAdmittedVersion(t *testing.T) {
	c := newClient(t, newFake(), transport.Config{})
	for _, v := range []string{"4.0", "4.0.20", "0.0.0.0", v4, v5, vR, "999999999.999999999.999999999.999999999"} {
		if got := present(c, v); got != v {
			t.Errorf("present(%q) = %q, want the version as it was", v, got)
		}
	}
}
