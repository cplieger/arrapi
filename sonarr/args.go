package sonarr

import "errors"

// A call refuses these arguments before it sends anything.
var (
	errSeriesID  = errors.New("arrapi: the series id must be 1 or more")
	errEpisodeID = errors.New("arrapi: the episode id must be 1 or more")
	errSeason    = errors.New("arrapi: the season number must be 0 or more")
)
