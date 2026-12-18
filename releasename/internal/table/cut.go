package table

import (
	"strings"
	"unicode"

	"github.com/cplieger/arrapi/v4/releasename"
)

// cutWords maps each word of an EditionRegex capture to its cut token; a
// word absent here is presentation or a connector (Cut, Edition, Version).
var cutWords = map[string]releasename.Cut{
	"theatrical":    releasename.CutTheatrical,
	"extended":      releasename.CutExtended,
	"directors":     releasename.CutDirectors,
	"ultimate":      releasename.CutUltimate,
	"final":         releasename.CutFinal,
	"assembly":      releasename.CutAssembly,
	"recut":         releasename.CutRecut,
	"despecialized": releasename.CutDespecialized,
	"special":       releasename.CutSpecial,
	"unrated":       releasename.CutUnrated,
	"uncut":         releasename.CutUncut,
	"uncensored":    releasename.CutUncensored,
	"fanedit":       releasename.CutFanEdit,
}

// CutOf reads an edition's words, joining the two the regex lets a
// separator split: Director.?s and Fan.?Edit.
func CutOf(edition string) releasename.Cut {
	words := strings.FieldsFunc(strings.ToLower(edition), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	var c releasename.Cut
	for i := 0; i < len(words); i++ {
		w := words[i]
		if i+1 < len(words) && (w == "director" && words[i+1] == "s" || w == "fan" && words[i+1] == "edit") {
			w += words[i+1]
			i++
		}
		c |= cutWords[w]
	}
	return c
}
