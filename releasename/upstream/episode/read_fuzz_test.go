// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

package episode

import (
	"testing"
	"unicode/utf8"
)

// FuzzRead_spans: Read never panics, every given span lies inside the name
// on rune boundaries and holds as many runes as its working text, an absent
// span holds no text, and at most one reading is chosen.
func FuzzRead_spans(f *testing.F) {
	for _, s := range []string{
		"Series.Title.S06E01b.Fade.Out.Fade.in.Part.2.1080p.DSNP.WEB-DL.AAC2.0.H.264-FLUX",
		"[Grp][中文][Show Name S02][05][1080p]",
		"puorG-462x.VTDH.p027.20E10S.wohS",
		"One Piece - 1234 [1080p]",
		"[SubDESU]_Show_One_07_(1280x720_x264-AAC)_[6B7FD717]",
		"Series.Title.2015.09.07.Part.2.720p.HULU.WEBRip.AAC2.0.H.264-Sonarr",
		"Show S０１E０２ 1080p",
		"【Grp】 Show - 05 【1080p】",
		"Show.S01E05-E99999.720p",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		got := Read(t.Context(), SetSonarrV4, name)
		inName := func(what string, sp Span) {
			if sp.Start < 0 || sp.Start > sp.End || sp.End > len(name) || !utf8.ValidString(name[sp.Start:sp.End]) {
				t.Fatalf("%s span %+v outside %q", what, sp, name)
			}
		}
		check := func(what string, sp Span, raw string) {
			switch sp.Origin {
			case OriginNone:
				if raw != "" {
					t.Fatalf("%s %q has no span", what, raw)
				}
			case OriginGiven:
				inName(what, sp)
				if utf8.RuneCountInString(name[sp.Start:sp.End]) != utf8.RuneCountInString(raw) {
					t.Fatalf("%s span %+v holds %q, working text %q", what, sp, name[sp.Start:sp.End], raw)
				}
			}
		}
		check("prefix", got.Prefix.Span, got.Prefix.Value)
		check("crc", got.CRC.Span, got.CRC.Value)
		chosenCount := 0
		for _, rd := range got.Readings {
			if rd.Chosen {
				chosenCount++
			}
			check("title", rd.Title.Span, rd.Title.Value)
			check("subgroup", rd.Info.Subgroup.Span, rd.Info.Subgroup.Value)
			check("hash", rd.Info.ReleaseHash.Span, rd.Info.ReleaseHash.Value)
			for _, tok := range rd.Captures {
				check("capture", tok.Span, tok.Raw)
				if tok.Marker.Origin == OriginGiven {
					inName("marker", tok.Marker)
				}
			}
		}
		if chosenCount > 1 || (chosenCount == 1) != (got.Outcome == OutcomeRead) {
			t.Fatalf("%d chosen readings, outcome %v", chosenCount, got.Outcome)
		}
	})
}
