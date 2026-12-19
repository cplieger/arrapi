package detect

import (
	"slices"
	"strconv"

	"github.com/cplieger/arrapi/v4"
)

// evidence is what says which API generations a server serves: /api's announcement
// when it was readable, else the generation of the status path that answered.
type evidence struct {
	current    string   // /api "current", or the answering status path's generation
	missing    string   // the generation whose status probe ended on a 404; "" when none did
	deprecated []string // well-formed tokens only; nil when /api was hidden
	announced  bool     // /api was readable
}

// selection is the engine a detection chose.
type selection struct {
	api        arrapi.API
	deprecated bool
}

// generation returns the number of a well-formed generation token, "v" and 1 to 3
// digits without a leading zero; ok is false for any other string.
func generation(tok string) (n int, ok bool) {
	if len(tok) < 2 || len(tok) > 4 || tok[0] != 'v' || tok[1] == '0' {
		return 0, false
	}
	for _, r := range tok[1:] {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(tok[1:])
	return n, err == nil
}

func (e evidence) lists(tok string) bool {
	return e.current == tok || slices.Contains(e.deprecated, tok)
}

// v5Unreachable is ReasonV5Unreachable's rule on both paths: a Sonarr client's v5
// status probe ended on a 404, and /api announced v5 as current or the hidden path's
// /api/v3 status answered at major 5 or later. major is that status's, nil at the 404.
func (e evidence) v5Unreachable(app string, major *int) bool {
	if app != arrapi.AppSonarr || e.missing != "v5" {
		return false
	}
	if e.announced {
		return e.current == "v5"
	}
	return major != nil && *major >= 5
}

// selectEngine applies the selection rule to a status answer from the application
// want that passed the not-an-API and header checks. It returns the reason of the
// refusal when no engine reads the server.
func selectEngine(want string, ev evidence, major int) (selection, arrapi.UnsupportedReason) {
	if want == arrapi.AppRadarr {
		if ev.lists("v3") {
			return selection{api: arrapi.APIv3, deprecated: ev.current != "v3"}, 0
		}
		return selection{}, arrapi.ReasonUnknownGeneration
	}
	// The Sonarr v4 (API v3) engine is chosen only for current "v3" at version major
	// 4. Sonarr 5 stores each series in its chosen order and its /api/v3 reports those
	// numbers as if they were aired, so the Sonarr v4 (API v3) engine would read wrong
	// numbers there.
	switch {
	case ev.lists("v5") && major >= 5:
		return selection{api: arrapi.APIv5, deprecated: ev.current != "v5"}, 0
	case ev.current == "v3" && major == 4:
		return selection{api: arrapi.APIv3}, 0
	case ev.v5Unreachable(want, &major):
		return selection{}, arrapi.ReasonV5Unreachable
	case ev.lists("v5") || ev.current == "v3":
		return selection{}, arrapi.ReasonUnsupportedVersion
	}
	return selection{}, arrapi.ReasonUnknownGeneration
}
