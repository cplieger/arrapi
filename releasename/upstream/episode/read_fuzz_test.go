// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

package episode

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// spanSeeds are FuzzRead_spans' seeds; TestSpanSeeds holds each to a reading.
var spanSeeds = []string{
	"Series.Title.S06E01b.Fade.Out.Fade.in.Part.2.1080p.DSNP.WEB-DL.AAC2.0.H.264-FLUX",
	"[Grp][中文][Show Name S02][05][1080p]",
	"puorG-462x.VTDH.p027.20E10S.wohS",
	"One Piece - 1234 [1080p]",
	"[SubDESU]_Show_One_07_(1280x720_x264-AAC)_[6B7FD717]",
	"Series.Title.2015.09.07.Part.2.720p.HULU.WEBRip.AAC2.0.H.264-Sonarr",
	"Show S０１E０２ 1080p",
	"【Grp】 Show - 05 【1080p】",
	"Show.1x05x06.720p.HDTV-Grp",
	"Show [01-02] [1080p] [ABCDEF12]",
	"Series T Se.3 afl.3 en 4",
	"Show [HDTV][Cap.101-102]",
}

// FuzzRead_spans: Read never panics; every given span lies inside the name
// on rune boundaries and slices to its working text after the reader's
// one-to-one substitutions; every number has a form and a marker; a given
// marker is the number itself for the dash and bare forms and otherwise ends
// where the number does and starts before it, on a rune its form reads and,
// but for an x form, with no digit before the number; an absent span holds
// no text; at most one reading is chosen.
func FuzzRead_spans(f *testing.F) {
	for _, s := range spanSeeds {
		f.Add(s)
	}
	brackets := strings.NewReplacer("【", "[", "】", "]")
	title := strings.NewReplacer("【", "[", "】", "]", ".", " ", "_", " ")
	f.Fuzz(func(t *testing.T, name string) {
		got := Read(t.Context(), SetSonarrV4, name)
		inName := func(what string, sp Span) {
			if sp.Start < 0 || sp.Start > sp.End || sp.End > len(name) || !utf8.ValidString(name[sp.Start:sp.End]) {
				t.Fatalf("%s span %+v outside %q", what, sp, name)
			}
		}
		check := func(what string, sp Span, raw string, sub *strings.Replacer) {
			switch sp.Origin {
			case OriginNone:
				if raw != "" {
					t.Fatalf("%s %q has no span", what, raw)
				}
			case OriginGiven:
				inName(what, sp)
				if src := sub.Replace(name[sp.Start:sp.End]); src != raw {
					t.Fatalf("%s span %+v holds %q, working text %q", what, sp, src, raw)
				}
			}
		}
		check("subgroup", got.Subgroup.Span, got.Subgroup.Value, brackets)
		check("crc", got.CRC.Span, got.CRC.Value, brackets)
		chosenCount := 0
		for _, rd := range got.Readings {
			if rd.Chosen {
				chosenCount++
			}
			check("title", rd.Title.Span, rd.Title.Value, title)
			check("subgroup", rd.Info.Subgroup.Span, rd.Info.Subgroup.Value, brackets)
			check("hash", rd.Info.ReleaseHash.Span, rd.Info.ReleaseHash.Value, brackets)
			for _, tok := range rd.Captures {
				check("capture", tok.Span, tok.Raw, brackets)
				if numeric[tok.Capture] {
					checkMarker(t, name, tok)
				}
			}
		}
		if chosenCount > 1 || (chosenCount == 1) != (got.Outcome == OutcomeRead) {
			t.Fatalf("%d chosen readings, outcome %v", chosenCount, got.Outcome)
		}
	})
}

// numeric is the set of number captures.
var numeric = func() map[Capture]bool {
	out := map[Capture]bool{}
	for _, gc := range groupCaptures {
		out[gc.capture] = gc.number
	}
	return out
}()

func checkMarker(t *testing.T, name string, tok Token) {
	t.Helper()
	if tok.Form < FormSPrefix || tok.Form > FormOther || tok.Marker.Origin == OriginNone {
		t.Fatalf("number %q: form %v, marker %+v", tok.Raw, tok.Form, tok.Marker)
	}
	alone := tok.Form == FormDash || tok.Form == FormBare
	if alone && tok.Marker != tok.Span {
		t.Fatalf("marker %+v form %v for number %+v", tok.Marker, tok.Form, tok.Span)
	}
	if tok.Marker.Origin != OriginGiven {
		return
	}
	if tok.Marker.Start < 0 || tok.Marker.Start > tok.Marker.End || tok.Marker.End > len(name) || !utf8.ValidString(name[tok.Marker.Start:tok.Marker.End]) {
		t.Fatalf("marker span %+v outside %q", tok.Marker, name)
	}
	if !alone && tok.Span.Origin == OriginGiven && (tok.Marker.End != tok.Span.End || tok.Marker.Start >= tok.Span.Start) {
		t.Fatalf("marker %+v form %v for number %+v", tok.Marker, tok.Form, tok.Span)
	}
	if !alone && !markerStart(tok.Form, name[tok.Marker.Start:]) {
		t.Fatalf("marker %q does not start as form %v reads", name[tok.Marker.Start:tok.Marker.End], tok.Form)
	}
	if tok.Form != FormX && tok.Span.Origin == OriginGiven && strings.ContainsFunc(name[tok.Marker.Start:tok.Span.Start], unicode.IsDigit) {
		t.Fatalf("marker %q holds a digit before its number, which no slot can", name[tok.Marker.Start:tok.Marker.End])
	}
}

// markerStart reports whether a marker's first rune is one its form reads:
// its symbol, the s of S02, the e or x of E05 and xE05, an x form's e, x or
// bare season, or a word's or one-letter prefix's letter.
func markerStart(f Form, s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	switch f {
	case FormBracket:
		return r == '[' || r == '【'
	case FormHash:
		return r == '#'
	case FormTilde:
		return r == '~'
	case FormSPrefix:
		return r == 's' || r == 'S'
	case FormEPrefix:
		return strings.ContainsRune("eExX", r)
	case FormX:
		return strings.ContainsRune("eExX", r) || unicode.IsDigit(r)
	}
	return unicode.IsLetter(r)
}

// TestSpanSeeds: every seed reads, so the fuzz target's checks run on them.
func TestSpanSeeds(t *testing.T) {
	for _, s := range spanSeeds {
		if got := Read(t.Context(), SetSonarrV4, s); got.Outcome != OutcomeRead {
			t.Errorf("%q: outcome %v %v, want read", s, got.Outcome, got.Refusal)
		}
	}
}
