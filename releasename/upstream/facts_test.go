// SPDX-License-Identifier: GPL-3.0-or-later AND GPL-3.0-only
// SPDX-FileCopyrightText: 2026 cplieger
// SPDX-FileCopyrightText: Sonarr contributors
// SPDX-FileCopyrightText: Radarr contributors

package upstream

import (
	"maps"
	"slices"
	"testing"

	"github.com/cplieger/arrapi/v4/releasename"
	"github.com/cplieger/arrapi/v4/releasename/internal/table"
)

var allHeights = []releasename.Resolution{
	releasename.R360p, releasename.R480p, releasename.R540p, releasename.R576p, releasename.R720p,
	releasename.R960p, releasename.R1080p, releasename.R1440p, releasename.R2160p,
}

// facts is the part of a Parsed that the resolution, revision, codec, remux
// and source steps set.
type facts struct {
	Revision   releasename.Revision
	Source     releasename.Source
	Resolution releasename.Resolution
	Codec      releasename.Codec
	Remux      bool
}

func factsOf(p releasename.Parsed) facts {
	return facts{Revision: p.Revision, Source: p.Source, Resolution: p.Resolution, Codec: p.Codec, Remux: p.Remux}
}

var (
	both    = []releasename.Kind{releasename.Episode, releasename.Movie}
	episode = []releasename.Kind{releasename.Episode}
	movie   = []releasename.Kind{releasename.Movie}
)

func TestReadFacts(t *testing.T) {
	const (
		bluRay = releasename.BluRay
		webDL  = releasename.WebDL
	)
	for _, c := range []struct {
		name  string
		kinds []releasename.Kind
		want  facts
	}{
		{"Show.S01E01.BD1080p", both, facts{Source: bluRay, Resolution: releasename.R1080p}},
		{"[Grp] Show - 01 [BD720p]", both, facts{Source: bluRay, Resolution: releasename.R720p}},
		{"Show.S01E01.1920x1080p", both, facts{Resolution: releasename.R1080p}},
		{"Show.S01E01.640x480p", both, facts{Resolution: releasename.R480p}},
		{"Show.S01E01.3840x2160p", both, facts{Resolution: releasename.R2160p}},
		{"Show.S01E01.Bluray2160p", both, facts{Source: bluRay, Resolution: releasename.R2160p}},
		{"Show.S01E01.960p.WEB-DL", both, facts{Source: webDL, Resolution: releasename.R960p}},
		{"Show.S01E01.1440p.WEB-DL", both, facts{Source: webDL, Resolution: releasename.R1440p}},
		{"Show.S01E01.UHD.BluRay", both, facts{Source: bluRay, Resolution: releasename.R2160p}},
		{"Show - 01 [4K]", both, facts{Resolution: releasename.R2160p}},
		{"Show.S01E01.1920x10800", both, facts{}},
		{"Show.S01E01.1920x1080p0", both, facts{}},
		{"[BD].41080p", both, facts{Source: bluRay}},
		{"[BD1080p].Bluray2160p", both, facts{Source: bluRay, Resolution: releasename.R1080p}},
		{"Show.S01E01.BluRay", both, facts{Source: bluRay}},
		{"Show.S01E01.WEBDL", both, facts{Source: webDL}},
		{"Show - S01E01 - Title [HDTV]", both, facts{Source: releasename.HDTV}},
		{"Show.S01E01.RawHD", both, facts{Source: releasename.RawHD}},
		{"Show.S01E01.RawHD.1080i", both, facts{Source: releasename.RawHD, Resolution: releasename.R1080p}},
		{"Show.S01E01.HR.WS.PDTV", both, facts{Source: releasename.PDTV}},
		{"Series.Title.S01E01.848x480", both, facts{Resolution: releasename.R480p}},
		{"Series.Title.S01E01.1280x720", both, facts{Resolution: releasename.R720p}},
		{"Series.Title.S01E01.1920x1080", both, facts{Resolution: releasename.R1080p}},
		{"[CR] Series Title - 004 [480p][48CE2D0F]", both, facts{Resolution: releasename.R480p}},
		{"Series.Title.S01E01.848x480.Bluray", both, facts{Source: bluRay, Resolution: releasename.R480p}},
		{"Series - S01E01 - Title [HDTV-1080p]", both, facts{Source: releasename.HDTV, Resolution: releasename.R1080p}},
		{"Series.Title.S10E09.Episode.Title.1080i.UPSCALE.HDTV.DD5.1.MPEG2-zebra", both, facts{Source: releasename.HDTV, Resolution: releasename.R1080p, Codec: releasename.CodecMPEG2}},
		{"Series.Title.S01E01.Bluray720p", both, facts{Source: bluRay, Resolution: releasename.R720p}},
		{"Series.Title.S01E01.Bluray1080p", both, facts{Source: bluRay, Resolution: releasename.R1080p}},
		{"Series.Title.S01E01.848x480.dvd", both, facts{Source: releasename.DVDSource, Resolution: releasename.R480p}},
		{"Series.Title.S01E01.1280x720.Bluray", both, facts{Source: bluRay, Resolution: releasename.R720p}},
		{"Series.Title.S01E01.1920x1080.Bluray", both, facts{Source: bluRay, Resolution: releasename.R1080p}},
		{"[Doki] Series - 02 (848x480 XviD BD MP3) [95360783]", both, facts{Source: bluRay, Resolution: releasename.R480p, Codec: releasename.CodecXviD}},
		{"Movie Name 2018 NEW PROPER 720p HD-CAM X264 HQ-CPG", movie, facts{Source: releasename.Cam, Resolution: releasename.R720p, Codec: releasename.CodecH264, Revision: releasename.Revision{Proper: true}}},
		{"Title.bd1080.x265", both, facts{Source: bluRay, Resolution: releasename.R1080p, Codec: releasename.CodecH265}},
		{"Title.bd720", both, facts{Source: bluRay, Resolution: releasename.R720p}},
		{"[BD].\uff141080p", both, facts{Source: bluRay}},
		{"Title.Remux.BDRemux.1080p", both, facts{Source: bluRay, Resolution: releasename.R1080p, Remux: true}},
		{"[Group] Show - 01 (1280x720p) [BD1080AF]", both, facts{Source: bluRay, Resolution: releasename.R720p}},
		{"Title.BD2160", both, facts{Source: bluRay, Resolution: releasename.R2160p}},
		{"Title.bd10800", both, facts{Source: bluRay}},
		{"Title.XBD1080", both, facts{Source: bluRay}},
		{"Title.BD1080界", both, facts{Source: bluRay}},
		{"Show.S01E01.1080p-GROUP.720p", both, facts{Resolution: releasename.R1080p}},

		{"[Grp] Show - 01 (WEB DL1080p)", both, facts{Source: webDL, Resolution: releasename.R1080p}},
		{"Show - 01v\u0663 [720p]", both, facts{Resolution: releasename.R720p}},
		{"Show - 01v2 [720p]", both, facts{Resolution: releasename.R720p, Revision: releasename.Revision{Version: 2, HasVersion: true}}},
		{"[Grp] Show - 01 [v3]", both, facts{Revision: releasename.Revision{Version: 3, HasVersion: true}}},
		{"Show - 01 [v0]", both, facts{Revision: releasename.Revision{HasVersion: true}}},
		{"Show.S01E01.REPACK2.HDTV", both, facts{Source: releasename.HDTV, Revision: releasename.Revision{Version: 2, HasVersion: true, Repack: true}}},
		{"Show.S01E01.RERIP2.HDTV", both, facts{Source: releasename.HDTV, Revision: releasename.Revision{Version: 2, HasVersion: true, Repack: true}}},
		{"Show.S01E01.PROPER.HDTV", both, facts{Source: releasename.HDTV, Revision: releasename.Revision{Proper: true}}},
		{"Show.S01E01.720p.v2.HDTV", episode, facts{Source: releasename.HDTV, Resolution: releasename.R720p, Revision: releasename.Revision{Version: 2, HasVersion: true}}},
		{"Show.S01E01.720p.v2.HDTV", movie, facts{Source: releasename.HDTV, Resolution: releasename.R720p}},
		{"Show.S01E01.REAL.REAL.HDTV", both, facts{Source: releasename.HDTV, Revision: releasename.Revision{Real: 2}}},
		{"Show.S01E01.real.HDTV", both, facts{Source: releasename.HDTV}},
		{"Show_S01E01_REAL_HDTV", both, facts{Source: releasename.HDTV}},

		{"Show.S01E01.x264", both, facts{Codec: releasename.CodecH264}},
		{"Show.S01E01.h264", both, facts{Codec: releasename.CodecH264}},
		{"Show.S01E01.AVC", both, facts{Codec: releasename.CodecH264}},
		{"Show.S01E01.x265", both, facts{Codec: releasename.CodecH265}},
		{"Show.S01E01.HEVC", both, facts{Codec: releasename.CodecH265}},
		{"Show.S01E01.h.265", both, facts{Codec: releasename.CodecH265}},
		{"Show.S01E01.x266", both, facts{Codec: releasename.CodecH266}},
		{"Show.S01E01.VVC", both, facts{Codec: releasename.CodecH266}},
		{"Show.S01E01.AV1", both, facts{Codec: releasename.CodecAV1}},
		{"Show.S01E01.VC-1", both, facts{Codec: releasename.CodecVC1}},
		{"Show.S01E01.MPEG2", both, facts{Codec: releasename.CodecMPEG2}},
		{"Show.S01E01.MPEG 2", both, facts{Codec: releasename.CodecMPEG2}},
		{"Show.S01E01.mpeg 2", both, facts{}},
		{"Show.S01E01.XviD", both, facts{Codec: releasename.CodecXviD}},
		{"Show.S01E01.XvidHD", both, facts{Codec: releasename.CodecXviD}},
		{"Show.S01E01.DivX", both, facts{Codec: releasename.CodecDivX}},
		{"Show.S01E01.XviD.DivX", both, facts{Codec: releasename.CodecXviD | releasename.CodecDivX}},
		{"Show.S01E01.x264.HEVC", both, facts{Codec: releasename.CodecH264 | releasename.CodecH265}},

		{"Movie.2008.REMUX.1080p.Bluray.AVC", both, facts{Source: bluRay, Resolution: releasename.R1080p, Codec: releasename.CodecH264, Remux: true}},
		{"Show.S01E01.1080p.BDRemux", both, facts{Source: bluRay, Resolution: releasename.R1080p, Remux: true}},
		{"Show.S01E01.2160p.UHD-Remux", both, facts{Source: bluRay, Resolution: releasename.R2160p, Remux: true}},
		{"Title.Remux", both, facts{Remux: true}},
		{"[Grp] Show - 01 [WEB 1080p] Remux", both, facts{Source: webDL, Resolution: releasename.R1080p, Remux: true}},
		{"Show.S01E01.HD.TV.Remux", both, facts{Source: releasename.HDTV, Remux: true}},
		{"Show.S01E01.SD.TV.Remux", both, facts{Source: releasename.SDTV, Remux: true}},
		{"Show.RawHD.Remux", both, facts{Source: releasename.RawHD, Remux: true}},
		{"This.Wonderful.Movie.1991.German.ML.1080p.BluRay.AVC-GeRMaNSCeNEGRoUP", movie, facts{Source: bluRay, Resolution: releasename.R1080p, Codec: releasename.CodecH264}},
		{"Movie Title 1976 2160p UHD Blu-ray DTS-HD MA 5.1 DV HDR HEVC-UNTOUCHED", movie, facts{Source: bluRay, Resolution: releasename.R2160p, Codec: releasename.CodecH265}},

		{"[Grp] Show - 01 (BD 1440x1080 x264)", both, facts{Source: bluRay, Resolution: releasename.R1080p, Codec: releasename.CodecH264}},
		{"[Grp] Show - 01 (1280x960)", both, facts{Resolution: releasename.R960p}},
		{"[Grp] Show - 01 (1280x716)", both, facts{Resolution: releasename.R720p}},
		{"[Grp] Show - 01 (640x476)", both, facts{Resolution: releasename.R480p}},
		{"[Grp] Show - 01 (1024x576)", both, facts{Resolution: releasename.R576p}},
		{"Movie 1920x696", both, facts{Resolution: releasename.R1080p}},
		{"Movie 1920×816", both, facts{Resolution: releasename.R1080p}},
		{"Movie 2560x1080", both, facts{Resolution: releasename.R1440p}},
		{"Movie 3840x1600", both, facts{Resolution: releasename.R2160p}},
		{"[Grp] Show - 01 (720x528)", both, facts{}},
		{"[Grp] Show - 01 (1080x264)", both, facts{Codec: releasename.CodecH264}},
		{"[Grp] Show - 01 (640x476) (1440x1080)", both, facts{}},
		{"[Grp] Show - 01 (720p 640x476)", both, facts{Resolution: releasename.R720p}},
		{"[Grp] Show - 01 (11440x1080)", both, facts{}},
		{"Show - 01 (R2DVD)", both, facts{Source: releasename.DVDSource}},
		{"Show_01_R2DVDRip_AC3", both, facts{Source: releasename.DVDSource}},
		{"Show - 01 (JPBD)", both, facts{Source: bluRay}},
		{"Show - 01 (USBDRip)", both, facts{Source: releasename.BDRip}},
		{"Show - 01 (ABD)", both, facts{}},
		{"Show - 01 (1080p WEB)", both, facts{Source: webDL, Resolution: releasename.R1080p}},
		{"[Web Episode Preview 04] Show", both, facts{}},
		{"[WEB 1080p] Show - 01", both, facts{Source: webDL, Resolution: releasename.R1080p}},
		{"[Grp] Show - 01 [BD-Remux]", both, facts{Source: bluRay, Remux: true}},
		{"[Grp] Show - 01 [BDRemux FLAC]", both, facts{Source: bluRay, Remux: true}},
		{"[FFF-Remux] Show - 17 [Dual-Audio]", both, facts{}},
		{"[FFF-UHD-Remux] Show - 17 [Dual-Audio]", both, facts{Resolution: releasename.R2160p}},
		{"[WEB] Episode 04", both, facts{Source: webDL}},
		{"映画JPBD部.東京Remux編.2024", both, facts{}},
		{"Movie 1280x800", both, facts{}},
		{"Show - 01 [ID-A1920x816B]", both, facts{}},
		{"Movie 4096x1716", both, facts{Resolution: releasename.R2160p}},
		{"Movie 2048x858", both, facts{Resolution: releasename.R1080p}},
	} {
		for _, k := range c.kinds {
			if got := factsOf(Parse(c.name, k)); got != c.want {
				t.Errorf("Parse(%q, %d) = %+v, want %+v", c.name, k, got, c.want)
			}
		}
	}
}

// TestReadFactsParsed: the facts in a whole Parsed, a streaming format beside
// a codec family keeping its Service.
func TestReadFactsParsed(t *testing.T) {
	got := Parse("Show.S01E01.1080p.AMZN.WEB-DL.H.265-GRP", releasename.Episode)
	want := releasename.Parsed{Group: "GRP", Service: "AMZN", Source: releasename.WebDL, Resolution: releasename.R1080p, Codec: releasename.CodecH265}
	if got != want {
		t.Errorf("Parse = %+v, want %+v", got, want)
	}
}

// TestCodecFamilyIsOneSpec: the table's message, never an index panic.
func TestCodecFamilyIsOneSpec(t *testing.T) {
	spec := table.Spec{Kind: "title", Pattern: "x"}
	for _, specs := range [][]table.Spec{nil, {spec, spec}} {
		func() {
			defer func() {
				if r := recover(); r != "upstream: codec family codec/x is not one title spec" {
					t.Errorf("%d specs: recovered %v", len(specs), r)
				}
			}()
			newFormats([]table.Format{{ID: "codec/x", Codec: releasename.CodecH264, Kind: releasename.Episode, Specs: specs}}, releasename.Episode)
		}()
	}
}

// TestHandMaps: each value map names exactly the groups its kind's compiled
// pattern holds.
func TestHandMaps(t *testing.T) {
	for _, k := range both {
		tb := &tables().movie
		if k == releasename.Episode {
			tb = &tables().episode
		}
		for _, c := range []struct {
			what   string
			groups []string
			want   []string
		}{
			{"heights", tb.heightRe.SubexpNames()[1:], slices.Collect(maps.Keys(heights))},
			{"codecGroups", tb.codecRe.SubexpNames()[1:], slices.Collect(maps.Keys(codecGroups))},
			{"the UHD alternative", tb.heightAlt.SubexpNames()[1:], []string{"R2160p"}},
			{"the version", tb.version.SubexpNames()[1:], []string{"version"}},
			{"the remux", tb.remux.SubexpNames()[1:], []string{"remux"}},
		} {
			if g, w := slices.Sorted(slices.Values(c.groups)), slices.Sorted(slices.Values(c.want)); !slices.Equal(g, w) {
				t.Errorf("kind %d %s: pattern groups %v, map %v", k, c.what, g, w)
			}
		}
		for s := range spelled {
			if m := tb.heightRe.Find(s, 0); m == nil || m[0] != 0 || m[1] != len(s) {
				t.Errorf("kind %d: %s is no whole match of the resolution pattern", k, s)
			}
		}
	}
}

// TestReadDetectionHeights: the height of each name the arrs' own tests say
// is read from the name, and of each CAM name that spells one.
func TestReadDetectionHeights(t *testing.T) {
	for _, c := range []struct {
		name string
		kind releasename.Kind
		want releasename.Resolution
	}{
		{"Series - S01E01 - Title [HDTV-1080p]", releasename.Episode, releasename.R1080p},
		{"Series.Title.S01E01.Bluray2160p", releasename.Episode, releasename.R2160p},
		{"Series.Title.S01E01.848x480.Bluray", releasename.Episode, releasename.R480p},
		{"Series.Title.S01E02.Chained.Heat.1080p.mkv", releasename.Episode, releasename.R1080p},
		{"Series - S01E01 - Title.720p.avi", releasename.Episode, releasename.R720p},
		{"Movie - 2018 [HDTV-1080p]", releasename.Movie, releasename.R1080p},
		{"Movie.Title.S10E09.Eddie.Murphy.The.Honeydrippers.1080i.UPSCALE.HDTV.DD5.1.MPEG2-zebra", releasename.Movie, releasename.R1080p},
		{"Movie.Title.2018.Bluray720p", releasename.Movie, releasename.R720p},
		{"Movie.Title.2018.Bluray1080p", releasename.Movie, releasename.R1080p},
		{"Movie.Title.2018.Bluray2160p", releasename.Movie, releasename.R2160p},
		{"Movie.Title.2018.848x480.dvd", releasename.Movie, releasename.R480p},
		{"Movie.Title.2018.848x480.Bluray", releasename.Movie, releasename.R480p},
		{"Movie.Title.2018.1280x720.Bluray", releasename.Movie, releasename.R720p},
		{"Movie.Title.2018.1920x1080.Bluray", releasename.Movie, releasename.R1080p},
		{"Movie.Title.2018.848x480", releasename.Movie, releasename.R480p},
		{"Movie.Title.2018.1280x720", releasename.Movie, releasename.R720p},
		{"Movie.Title.2018.1920x1080", releasename.Movie, releasename.R1080p},
		{"Movie.Name.S01E02.Chained.Heat.1080p.mkv", releasename.Movie, releasename.R1080p},
		{"Movie Name - S01E01 - Title.720p.avi", releasename.Movie, releasename.R720p},
		{"Movie Name (2022) 1080p HQCAM ENG x264 AAC - QRips", releasename.Movie, releasename.R1080p},
		{"Movie Name (2018) 720p Hindi HQ CAMrip x264 AAC 1.4GB", releasename.Movie, releasename.R720p},
		{"Movie Name (2022) New HDCAMRip 1080p [Love Rulz]", releasename.Movie, releasename.R1080p},
		{"Movie.Name.2024.NEWCAM.1080p.HEVC.AC3.English-RypS", releasename.Movie, releasename.R1080p},
	} {
		if got := Parse(c.name, c.kind).Resolution; got != c.want {
			t.Errorf("Parse(%q, %d).Resolution = %d, want %d", c.name, c.kind, got, c.want)
		}
	}
}
