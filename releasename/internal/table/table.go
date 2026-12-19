// Package table is the schema of the generated pattern table that package
// upstream parses with, and the adapters that compile its rows.
package table

import (
	"github.com/cplieger/arrapi/v4/releasename"
	"github.com/cplieger/arrapi/v4/releasename/internal/netregex"
)

// Symbol is one imported C# symbol: a pattern as published with its options,
// or a list's or enum's data. Ported is set instead of Pattern on a symbol
// upstream ports by hand: the sha256 of the upstream text the port was
// written from.
type Symbol struct {
	Groups      map[string]releasename.Source
	ID          string
	Pattern     string
	Replacement string
	Ported      string
	Values      []string
	Options     netregex.Options
}

// Format is one kind's file of a TRaSH custom format: a streaming format
// with its Label, or a codec family with its Codec and one title spec.
type Format struct {
	ID, Label string
	Specs     []Spec
	Kind      releasename.Kind
	Codec     releasename.Codec
}

// KindSuffix is the suffix the manifest puts on a kind's ids.
var KindSuffix = [...]string{releasename.Episode: "episode", releasename.Movie: "movie"}

// Spec is one specification: a title or group pattern, which upstream
// compiles under IgnoreCase, or the Sources a Source specification accepts.
type Spec struct {
	Kind             string // title, SpecGroup or SpecSource
	Pattern          string
	Sources          []releasename.Source
	Negate, Required bool
}

// The specification kinds the generator writes besides title.
const (
	SpecGroup  = "group"
	SpecSource = "source"
)

// Compile compiles the symbol's pattern with its options.
func (s *Symbol) Compile() (*netregex.Regexp, error) {
	return netregex.Compile(s.Pattern, s.Options)
}

// Compile compiles the specification's pattern under IgnoreCase.
func (s *Spec) Compile() (*netregex.Regexp, error) {
	return netregex.Compile(s.Pattern, netregex.Options{IgnoreCase: true})
}

// Group returns a named group's text in m, a match of re.
func Group(re *netregex.Regexp, s string, m []int, name string) (string, bool) {
	i := re.SubexpIndex(name)
	if i < 0 || m[2*i] < 0 {
		return "", false
	}
	return s[m[2*i]:m[2*i+1]], true
}

// Replacer is a RegexReplace: its pattern and its literal replacement.
type Replacer struct {
	Re   *netregex.Regexp
	With string
}

// Replace replaces every match in s.
func (r Replacer) Replace(s string) string { return r.Re.Replace(s, r.With) }
