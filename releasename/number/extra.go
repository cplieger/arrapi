package number

import (
	"regexp"
	"strings"
)

// Extra is what a file is when its name says that it is no plain episode.
type Extra uint8

// The kinds of extras. A Special is an episode of its own; the others are not.
const (
	Plain   Extra = iota
	Special       // OVA, OAD, SP1, Special
	Credits       // NCOP, NCED, a creditless or clean opening or ending, OP1, ED
	Promo         // PV, CM, trailer, teaser, preview
	Menu
	Sample
	Bonus // extras, omake, end cards, interviews
)

// extraRe splits a word that can name an extra from what is glued to it: the
// season or disc before it, a count and a variant's letter after it, as in
// "S01NCED", "BDMenu", "NCOP1a" and "OVA2v2".
var extraRe = regexp.MustCompile(`(?i)^(?:s\d+|bd|dvd)?([a-z]+?)(s?)(\d{1,3}[a-z]?)?$`)

// extraWords are the words that name an extra. A capital one is a word in many
// titles ("Takt.Op.Destiny"), so it counts in capitals alone. firm ones count
// wherever they stand, the others only where the title is over: a number, a
// bracket, a " - " or the name's end follows, so "Today's Menu for ..." is none.
var extraWords = map[string]word{
	"ncop":       {extra: Credits, firm: true},
	"nced":       {extra: Credits, firm: true},
	"creditless": {extra: Credits, firm: true},
	"textless":   {extra: Credits, firm: true},
	"op":         {extra: Credits, capital: true},
	"ed":         {extra: Credits, capital: true},
	"opening":    {extra: Credits},
	"ending":     {extra: Credits},
	"pv":         {extra: Promo, capital: true},
	"cm":         {extra: Promo, capital: true},
	"trailer":    {extra: Promo},
	"teaser":     {extra: Promo},
	"preview":    {extra: Promo},
	"menu":       {extra: Menu},
	"extra":      {extra: Bonus},
	"bonus":      {extra: Bonus},
	"omake":      {extra: Bonus},
	"endcard":    {extra: Bonus},
	"interview":  {extra: Bonus},
	"ova":        {extra: Special},
	"oad":        {extra: Special},
	"sp":         {extra: Special, capital: true},
	"special":    {extra: Special},
}

type word struct {
	extra         Extra
	capital, firm bool
}

// extraWord is the word in extraRe's match m, a plural's too.
func extraWord(m []string) (word, bool) {
	if m == nil {
		return word{}, false
	}
	if w, ok := extraWords[strings.ToLower(m[1]+m[2])]; ok {
		return w, true
	}
	w, ok := extraWords[strings.ToLower(m[1])]
	return w, ok
}

// extraOf returns what the first word that names an extra says, a Special only
// when no other does.
func extraOf(toks []token) Extra {
	found := Plain
	for k := range toks {
		switch e := extraAt(toks, k); e {
		case Plain:
		case Special:
			found = Special
		default:
			return e
		}
	}
	return found
}

// extraAt returns what the word at token k says, Plain for any other word.
func extraAt(toks []token, k int) Extra {
	t := toks[k]
	// "Shomin Sample - 12" is a show, so this word stands first or last.
	if strings.EqualFold(t.text, "sample") && (k == 0 || t.after == "" || t.after[0] != ' ' && spacedEnd(toks, k)) {
		return Sample
	}
	m := extraRe.FindStringSubmatch(t.text)
	w, ok := extraWord(m)
	if !ok {
		m = extraRe.FindStringSubmatch(t.text[:bare(t.text)]) // "NCED01v2", but not "PV2"
		if w, ok = extraWord(m); !ok {
			return Plain
		}
	}
	counted := m[3] != ""
	switch {
	case w.capital && m[1] != strings.ToUpper(m[1]):
		return Plain
	case w.firm || counted:
		return w.extra
	case !ends(toks, k), t.group && (k+1 == len(toks) || !toks[k+1].group):
		// The bracket a name begins with is who made it, unless a number stands
		// in it: "[PV 01] Show".
		return Plain
	}
	return w.extra
}

// ends reports whether no further word follows token k: a number, a bracket, a
// " - ", a file suffix or nothing at all.
func ends(toks []token, k int) bool {
	if k+1 == len(toks) || closes(toks, k) {
		return true
	}
	next := toks[k+1].text
	_, isNumber := number(next)
	return isNumber || version(next) || eNumbers(next) != nil
}
