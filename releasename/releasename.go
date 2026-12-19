package releasename

// Kind is the grammar a name is read with; the zero value and any other
// value read as nothing.
type Kind uint8

// The kinds: Episode reads with Sonarr's grammar, Movie with Radarr's.
const (
	Episode Kind = iota + 1
	Movie
)

// Source is the source a name states, as the imported source patterns label
// it. A remux is not a source: Parsed.Remux states it.
type Source uint8

// The sources upstream's patterns name; SourceUnknown is a name none matched.
const (
	SourceUnknown Source = iota
	BluRay
	BDRip
	BRRip
	WebDL
	WebRip
	HDTV
	SDTV
	PDTV
	DSR
	TVRip
	RawHD
	DVDSource
	DVDR
	Cam
	Telesync
	Telecine
	Screener
	Regional
	Workprint
)

// Cut is a set of cut tokens read from the movie grammar's EditionRegex
// captures; zero is unlabelled. Presentation words (IMAX, Open Matte,
// Remastered, Collector's, Signature and the like) never set a bit.
type Cut uint16

// The cut tokens.
const (
	CutTheatrical Cut = 1 << iota
	CutExtended
	CutDirectors
	CutUltimate
	CutFinal
	CutAssembly
	CutRecut
	CutDespecialized
	CutSpecial
	CutUnrated
	CutUncut
	CutUncensored
	CutFanEdit
)

// Resolution is the height in lines a name states; zero is none stated.
type Resolution uint16

// The heights the imported resolution patterns spell.
const (
	R360p  Resolution = 360
	R480p  Resolution = 480
	R540p  Resolution = 540
	R576p  Resolution = 576
	R720p  Resolution = 720
	R960p  Resolution = 960
	R1080p Resolution = 1080
	R1440p Resolution = 1440
	R2160p Resolution = 2160
)

// Revision is what a name states about its revision: the tokens, not a
// revision number, which each app derives with its own rule.
type Revision struct {
	// Version is the digit a version token states (v2, [v3], REPACK2), read
	// only when HasVersion.
	Version uint8
	// Real is how many REAL tokens the name holds.
	Real       uint8
	HasVersion bool
	// Proper is a PROPER token; Repack a REPACK or RERIP token.
	Proper, Repack bool
}

// Codec is the set of video codec families a name names; zero is none.
type Codec uint8

// The codec families.
const (
	CodecH264 Codec = 1 << iota // x264, h264, AVC
	CodecH265                   // x265, h265, HEVC
	CodecH266                   // x266, h266, VVC
	CodecAV1
	CodecVC1
	CodecMPEG2
	CodecXviD // XviD, XvidHD
	CodecDivX
)

// Parsed is one name read by the imported tables; the zero value is a name
// nothing matched, and each zero field a fact the name does not state.
type Parsed struct {
	// Group is the release group after upstream's clean, exception and
	// invalid-group steps; "" when none.
	Group string
	// Service is a TRaSH streaming custom format's label, set only when that
	// format's specifications hold, its Source condition included; "" when
	// none or when two formats with different labels hold.
	Service string
	// Revision is the name's revision tokens.
	Revision Revision
	// Source is the name's source; upstream.Parse states which label wins when
	// the name carries several.
	Source Source
	// Resolution is the height the name spells: a height the source, the
	// codec or the file extension would imply is never read.
	Resolution Resolution
	// Cut is the cut tokens of every edition label in the name.
	Cut Cut
	// Codec is every codec family the name names.
	Codec Codec
	// Remux is a remux token in the name, whatever its Source.
	Remux bool
}

// MaxNameLen bounds what a parse reads: the name as given, cut to this many
// bytes at a rune boundary.
const MaxNameLen = 512
