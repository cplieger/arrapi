// SPDX-License-Identifier: GPL-3.0-or-later AND GPL-3.0-only
// SPDX-FileCopyrightText: 2026 cplieger
// SPDX-FileCopyrightText: Sonarr contributors

package episode

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// TestTitleKey pins each line's CleanSeriesTitle on series text: the percent
// rewrite on both, then v4's RemoveAccent (FormD, the nonspacing marks
// dropped), which keeps a letter with no decomposition, and v5's
// RemoveDiacritics, which maps it through Diacritical.Net's provider (æ, đ,
// ł, ß) and Sonarr's own (ð, þ). The fold runs after ToLowerInvariant, so a
// lower-case letter it maps to a capital keeps the capital (ɢ to G,
// DefaultDiacriticProvider.cs:360).
func TestTitleKey(t *testing.T) {
	for _, tc := range []struct{ title, v4, v5 string }{
		{"3% (2016)", "3percent2016", "3percent2016"},
		{"Æon Flux", "æonflux", "aeonflux"},
		{"Đaka", "đaka", "daka"},
		{"Łódź", "łodz", "lodz"},
		{"Straße", "straße", "strasse"},
		{"Ðoom", "ðoom", "doom"},
		{"Þór", "þor", "thor"},
		{"vɢ", "vɢ", "vG"},
	} {
		t.Run(tc.title, func(t *testing.T) {
			for set, want := range map[Set]string{SetSonarrV4: tc.v4, SetSonarrV5: tc.v5} {
				if got, err := TitleKey(set, tc.title); err != nil || got != want {
					t.Errorf("%v: %q, %v; want %q", set, got, err, want)
				}
			}
		})
	}
}

// TestTitleKeyOfReadings: the key of a reading's title is the reading's
// TitleKey, on both lines.
func TestTitleKeyOfReadings(t *testing.T) {
	for _, set := range []Set{SetSonarrV4, SetSonarrV5} {
		for _, name := range []string{"The.Séries.and.Title.S01E01.720p.HDTV.x264-Grp", "Straße.S01E01.720p", "3%.S01E01.720p.HDTV-Grp"} {
			_, rd := mustChoose(t, set, name)
			if got, err := TitleKey(set, rd.Title.Value); err != nil || got != rd.TitleKey {
				t.Errorf("%v %q: TitleKey %q, %v; the reading's %q", set, name, got, err, rd.TitleKey)
			}
		}
	}
}

// TestTitleKeyRefusals: TitleKey refuses what Read refuses, with the reason,
// and a title its budget runs out on.
func TestTitleKeyRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, title string
		want        ReadReason
	}{
		{"length", strings.Repeat("a", MaxNameLen+1), ReasonLength},
		{"utf8", "Show\xff", ReasonUTF8},
		{"rune", "Show \u212a", ReasonRune}, // the Kelvin sign
		{"rune outside the BMP", "Show 😀", ReasonRune},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, set := range []Set{SetSonarrV4, SetSonarrV5} {
				_, err := TitleKey(set, tc.title)
				if re, ok := errors.AsType[*RefusalError](err); !ok || re.Reason != tc.want {
					t.Errorf("%v: %v, want a refusal for %v", set, err, tc.want)
				}
			}
		})
	}
	if _, err := TitleKey(Set(0), "Show"); err == nil {
		t.Error("a set the package does not carry gave a key")
	}
	for _, title := range []string{"Show", "2016"} { // "2016" returns before any regex
		_, err := titleKeyOf(unbounded[SetSonarrV5], title, time.Nanosecond)
		if re, ok := errors.AsType[*RefusalError](err); !ok || re.Reason != ReasonBudget {
			t.Errorf("%q, a budget that runs out at once: %v, want a refusal for budget", title, err)
		}
	}
}

// TestRemoveDiacritics: a rune outside the BMP is kept, as the package's
// UTF-16 walk keeps both surrogates, which no key matches.
func TestRemoveDiacritics(t *testing.T) {
	if got := unboundedRules(SetSonarrV5).removeDiacritics("a😀ð"); got != "a😀d" {
		t.Errorf("removeDiacritics: %q, want a😀d", got)
	}
}
