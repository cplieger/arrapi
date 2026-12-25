// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

package upstream

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/cplieger/arrapi/v4/releasename"
)

// This file holds the readings that are arrapi's own: spellings names use and
// neither Sonarr nor Radarr reads. Each is asked only after upstream's, and the
// source and the remux token not in the group, whose name can hold the word
// (DHD-Remux).

var (
	// ownDisc is a disc with its region or country glued on (R2DVD, JPBD).
	ownDisc = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])(?:R[1-6]J?|JPN?|USA?|UK|EU|ITA?|FR|GER?|KR|HK|TW|AU)(?:(DVD(?:Rip)?)|(BDRip)|(BD))(?:$|[^\p{L}\p{N}])`)
	// ownWeb is a bare WEB between a height and a closing bracket.
	ownWeb = regexp.MustCompile(`(?i)(?:720|1080|2160)p[-. ]WEB[)\]]`)
	// ownRemux is a remux token after any mark (BD-Remux, [BDRemux).
	ownRemux = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])(?:(BD|UHD)[-. ]?)?Remux(?:$|[^\p{L}\p{N}])`)
	// webTitle is what follows a "[Web " that opens a title and names no source.
	webTitle  = regexp.MustCompile(`(?i)^(?:Episode|Preview|Special|Series|Comic|Extra)`)
	frameSize = regexp.MustCompile(`(\d{3,4})[xX×](\d{3,4})`)
)

// ownSource is the source s states in arrapi's own spellings.
func ownSource(s string) releasename.Source {
	if m := ownRemux.FindStringSubmatch(s); len(m) == 2 && m[1] != "" {
		return releasename.BluRay
	}
	if m := ownDisc.FindStringSubmatch(s); m != nil {
		switch {
		case m[1] != "":
			return releasename.DVDSource
		case m[2] != "":
			return releasename.BDRip
		}
		return releasename.BluRay
	}
	if ownWeb.MatchString(s) {
		return releasename.WebDL
	}
	return releasename.SourceUnknown
}

// frameHeight is the height of the full picture that the frame sizes in s are
// cut from: 1920x816 and 1440x1080 are 1080p. Two sizes of different heights
// state none, and neither does a shape no picture has, such as "1080x264".
func frameHeight(s string) releasename.Resolution {
	var h releasename.Resolution
	for _, m := range frameSize.FindAllStringSubmatchIndex(s, -1) {
		before, _ := utf8.DecodeLastRuneInString(s[:m[0]])
		after, _ := utf8.DecodeRuneInString(strings.TrimPrefix(strings.ToLower(s[m[1]:min(m[1]+8, len(s))]), "p"))
		if alnum(before) || alnum(after) {
			continue
		}
		width, _ := strconv.Atoi(s[m[2]:m[3]])
		height, _ := strconv.Atoi(s[m[4]:m[5]])
		if width*10 < height*12 || width*10 > height*28 {
			continue
		}
		one := fullHeight(width, height)
		if one != 0 && h != 0 && one != h {
			return 0
		}
		h = max(h, one)
	}
	return h
}

// fullHeight is the larger of what the two sides stand for, since a frame is
// cut on one side and rounded a little on the other. A width stands for no
// height the frame already passes: 1280x800 is no 720p.
func fullHeight(width, height int) releasename.Resolution {
	var h releasename.Resolution
	for _, f := range []struct {
		h                    releasename.Resolution
		width, fromW         int
		fromHeight, toHeight int
	}{
		{h: releasename.R480p, fromHeight: 460, toHeight: 480},
		{h: releasename.R540p, fromHeight: 540, toHeight: 540},
		{h: releasename.R576p, fromHeight: 576, toHeight: 576},
		{h: releasename.R720p, fromW: 1240, width: 1280, fromHeight: 700, toHeight: 720},
		{h: releasename.R960p, fromHeight: 960, toHeight: 960},
		{h: releasename.R1080p, fromW: 1840, width: 2048, fromHeight: 1020, toHeight: 1088},
		{h: releasename.R1440p, fromW: 2480, width: 2560, fromHeight: 1400, toHeight: 1440},
		{h: releasename.R2160p, fromW: 3700, width: 4096, fromHeight: 2060, toHeight: 2160},
	} {
		if height >= f.fromHeight && height <= f.toHeight || width >= f.fromW && width <= f.width && height <= int(f.h) {
			h = f.h
		}
	}
	return h
}

// opensTitle reports a match of the anime WEB pattern, ending at end, that
// opens a title ("[Web Episode Preview 04]").
func opensTitle(s string, end int) bool {
	return s[end-1] != ']' && webTitle.MatchString(strings.TrimLeft(s[end:], " ."))
}
