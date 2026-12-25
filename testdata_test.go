package arrapi

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// private is what a recording of a real server can hold and these must not: an
// address, a hash, a key, a home folder.
var private = regexp.MustCompile(`(?i)https?:|[0-9a-f]{32}|\b(192\.168|10\.\d+|172\.(1[6-9]|2\d|3[01]))\.\d+|passkey|apikey|api_key|/home/|/Users/`)

func TestRecordingsHoldNothingPrivate(t *testing.T) {
	files := 0
	err := filepath.WalkDir("testdata", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files++
		b, err := os.ReadFile(path)
		if private.Match(b) {
			t.Errorf("%s holds something private", path)
		}
		return err
	})
	if err != nil || files < 30 {
		t.Fatalf("read %d files: %v", files, err)
	}
}
