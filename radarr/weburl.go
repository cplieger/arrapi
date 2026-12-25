package radarr

import (
	"strconv"
	"strings"

	"github.com/cplieger/arrapi/v4/internal/transport"
)

// WebURL returns the web UI page of the movie under baseURL, {base}/movie/{TMDB id},
// or "" when baseURL is empty or does not parse, or the movie has no TMDB id. A user
// name or password in baseURL is dropped, so the link carries no credential. Radarr
// sets a movie's title slug to its TMDB id, and the UI route is not API-versioned.
func (m *Movie) WebURL(baseURL string) string {
	baseURL = transport.DropUserinfo(baseURL)
	if baseURL == "" || m.IDs.TMDB <= 0 {
		return ""
	}
	return strings.TrimRight(baseURL, "/") + "/movie/" + strconv.Itoa(m.IDs.TMDB)
}
