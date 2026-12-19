package main

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestReadConstNamesSkipsEmptyBlocks: a const () declaration holds no type
// to read, and the typed block after it is still read.
func TestReadConstNamesSkipsEmptyBlocks(t *testing.T) {
	name := filepath.Join(t.TempDir(), "types.go")
	src := "package releasename\n\ntype Codec uint8\n\nconst ()\n\nconst (\n\tCodecA Codec = 1 << iota\n\tCodecB\n)\n"
	if err := os.WriteFile(name, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readConstNames(name, "Codec")
	if err != nil {
		t.Fatal(err)
	}
	if names := slices.Sorted(maps.Keys(got)); !slices.Equal(names, []string{"CodecA", "CodecB"}) {
		t.Errorf("readConstNames = %v, want CodecA and CodecB", names)
	}
}
