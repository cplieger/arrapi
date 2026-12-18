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
// it.
type Source uint8

// The sources upstream's patterns name; SourceUnknown is a name none matched.
const (
	SourceUnknown Source = iota
	BluRay
	Remux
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

// Parsed is one name read by the imported tables; the zero value is a name
// nothing matched.
type Parsed struct {
	// Group is the release group after upstream's clean, exception and
	// invalid-group steps; "" when none.
	Group string
	// Service is a TRaSH streaming custom format's label, set only when that
	// format's specifications hold, its Source condition included; "" when
	// none or when two formats with different labels hold.
	Service string
	// Source is the name's source; upstream.Parse states which label wins when
	// the name carries several.
	Source Source
	// Cut is the cut tokens of every edition label in the name.
	Cut Cut
}

// MaxNameLen bounds what a parse reads: the name as given, cut to this many
// bytes at a rune boundary.
const MaxNameLen = 512
