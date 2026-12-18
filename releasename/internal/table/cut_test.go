package table

import (
	"testing"

	"github.com/cplieger/arrapi/v4/releasename"
)

func TestCutOf(t *testing.T) {
	for _, c := range []struct {
		edition string
		want    releasename.Cut
	}{
		{"", 0},
		{"Remastered", 0},
		{"Director's Cut", releasename.CutDirectors},
		{"Directors.Cut", releasename.CutDirectors},
		{"DIRECTOR S CUT", releasename.CutDirectors},
		{"Director", 0},
		{"Fan.Edit", releasename.CutFanEdit},
		{"FanEdit", releasename.CutFanEdit},
		{"Fan", 0},
		{"Extended.Unrated", releasename.CutExtended | releasename.CutUnrated},
		{"Final-Cut 2", releasename.CutFinal},
		{"theatrical theatrical", releasename.CutTheatrical},
	} {
		if got := CutOf(c.edition); got != c.want {
			t.Errorf("CutOf(%q) = %b, want %b", c.edition, got, c.want)
		}
	}
}

// TestCutWordsCoverEveryCut: each Cut constant is the token of exactly one
// word, so no cut is unreadable or read twice.
func TestCutWordsCoverEveryCut(t *testing.T) {
	seen := map[releasename.Cut]string{}
	for word, c := range cutWords {
		if prev, ok := seen[c]; ok {
			t.Errorf("%q and %q both read as %b", prev, word, c)
		}
		seen[c] = word
	}
	for c := releasename.CutTheatrical; c <= releasename.CutFanEdit; c <<= 1 {
		if _, ok := seen[c]; !ok {
			t.Errorf("no word reads as %b", c)
		}
	}
}
