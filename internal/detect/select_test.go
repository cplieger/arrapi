package detect

import (
	"fmt"
	"strings"
	"testing"

	"github.com/cplieger/arrapi/v4"
)

func TestSelectEngine(t *testing.T) {
	announced := func(current string, deprecated ...string) evidence {
		return evidence{current: current, deprecated: deprecated, announced: true}
	}
	hiddenV5, fallbackV3, radarrV3 := evidence{current: "v5"}, evidence{current: "v3", missing: "v5"}, evidence{current: "v3"}
	tests := []struct {
		name       string
		want       string
		ev         evidence
		major      int
		api        arrapi.API
		deprecated bool
		reason     arrapi.UnsupportedReason
	}{
		{"Sonarr 4 announcing API v3", arrapi.AppSonarr, announced("v3"), 4, arrapi.APIv3, false, 0},
		{"Sonarr 4 announcing API v3 and listing v5", arrapi.AppSonarr, announced("v3", "v5"), 4, arrapi.APIv3, false, 0},
		{"Sonarr 4 on the fallback v3", arrapi.AppSonarr, fallbackV3, 4, arrapi.APIv3, false, 0},
		{"Sonarr 5 announcing API v5", arrapi.AppSonarr, announced("v5", "v3"), 5, arrapi.APIv5, false, 0},
		{"Sonarr 6 announcing API v5", arrapi.AppSonarr, announced("v5", "v3"), 6, arrapi.APIv5, false, 0},
		{"Sonarr 5 on the hidden v5", arrapi.AppSonarr, hiddenV5, 5, arrapi.APIv5, false, 0},
		{"Sonarr 6 on the hidden v5", arrapi.AppSonarr, hiddenV5, 6, arrapi.APIv5, false, 0},
		{"Sonarr 5 announcing API v3 and listing v5", arrapi.AppSonarr, announced("v3", "v5"), 5, arrapi.APIv5, true, 0},
		{"Sonarr 6 announcing API v3 and listing v5", arrapi.AppSonarr, announced("v3", "v5"), 6, arrapi.APIv5, true, 0},
		{"Sonarr 5 announcing v6 and deprecating v5", arrapi.AppSonarr, announced("v6", "v5"), 5, arrapi.APIv5, true, 0},
		{"Sonarr 6 announcing v6 and deprecating v5", arrapi.AppSonarr, announced("v6", "v5"), 6, arrapi.APIv5, true, 0},
		{"Sonarr 5 on the fallback v3", arrapi.AppSonarr, fallbackV3, 5, "", false, arrapi.ReasonV5Unreachable},
		{"Sonarr 6 on the fallback v3", arrapi.AppSonarr, fallbackV3, 6, "", false, arrapi.ReasonV5Unreachable},
		{"Sonarr 3 announcing API v3", arrapi.AppSonarr, announced("v3"), 3, "", false, arrapi.ReasonUnsupportedVersion},
		{"Sonarr 5 announcing API v3", arrapi.AppSonarr, announced("v3"), 5, "", false, arrapi.ReasonUnsupportedVersion},
		{"Sonarr 6 announcing API v3", arrapi.AppSonarr, announced("v3"), 6, "", false, arrapi.ReasonUnsupportedVersion},
		{"Sonarr 3 announcing API v3 and listing v5", arrapi.AppSonarr, announced("v3", "v5"), 3, "", false, arrapi.ReasonUnsupportedVersion},
		{"Sonarr 3 on the fallback v3", arrapi.AppSonarr, fallbackV3, 3, "", false, arrapi.ReasonUnsupportedVersion},
		{"Sonarr 3 on the hidden v5", arrapi.AppSonarr, hiddenV5, 3, "", false, arrapi.ReasonUnsupportedVersion},
		{"Sonarr 4 on the hidden v5", arrapi.AppSonarr, hiddenV5, 4, "", false, arrapi.ReasonUnsupportedVersion},
		{"Sonarr 4 announcing API v5", arrapi.AppSonarr, announced("v5", "v3"), 4, "", false, arrapi.ReasonUnsupportedVersion},
		{"Sonarr 3 announcing API v5", arrapi.AppSonarr, announced("v5"), 3, "", false, arrapi.ReasonUnsupportedVersion},
		{"Sonarr 4 announcing v6 and deprecating v5", arrapi.AppSonarr, announced("v6", "v5"), 4, "", false, arrapi.ReasonUnsupportedVersion},
		{"Sonarr 3 announcing v6 and deprecating v5", arrapi.AppSonarr, announced("v6", "v5"), 3, "", false, arrapi.ReasonUnsupportedVersion},
		{"Sonarr 3 announcing only v6", arrapi.AppSonarr, announced("v6"), 3, "", false, arrapi.ReasonUnknownGeneration},
		{"Sonarr 5 announcing only v6", arrapi.AppSonarr, announced("v6"), 5, "", false, arrapi.ReasonUnknownGeneration},
		{"Sonarr 6 announcing only v6", arrapi.AppSonarr, announced("v6"), 6, "", false, arrapi.ReasonUnknownGeneration},
		{"Radarr 4 announcing API v3", arrapi.AppRadarr, announced("v3"), 4, arrapi.APIv3, false, 0},
		{"Radarr 6 announcing API v3", arrapi.AppRadarr, announced("v3"), 6, arrapi.APIv3, false, 0},
		{"Radarr 3 with the API root hidden", arrapi.AppRadarr, radarrV3, 3, arrapi.APIv3, false, 0},
		{"Radarr 5 with the API root hidden", arrapi.AppRadarr, radarrV3, 5, arrapi.APIv3, false, 0},
		{"Radarr 7 announcing v4 and deprecating v3", arrapi.AppRadarr, announced("v4", "v3"), 7, arrapi.APIv3, true, 0},
		{"Radarr 7 announcing only v4", arrapi.AppRadarr, announced("v4"), 7, "", false, arrapi.ReasonUnknownGeneration},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sel, reason := selectEngine(tc.want, tc.ev, tc.major)
			if reason != tc.reason {
				t.Fatalf("reason = %v, want %v", reason, tc.reason)
			}
			if sel.api != tc.api || sel.deprecated != tc.deprecated {
				t.Errorf("selection = %+v, want API %q deprecated %v", sel, tc.api, tc.deprecated)
			}
		})
	}
}

func TestGeneration(t *testing.T) {
	tests := []struct {
		tok string
		n   int
		ok  bool
	}{
		{"v3", 3, true},
		{"v5", 5, true},
		{"v123", 123, true},
		{"v9", 9, true},
		{"v10", 10, true},
		{"v", 0, false},
		{"v0", 0, false},
		{"v05", 0, false},
		{"v1234", 0, false},
		{"V5", 0, false},
		{"../x", 0, false},
		{"v5 ", 0, false},
		{"v-1", 0, false},
		{"v+1", 0, false},
		{"5", 0, false},
		{"", 0, false},
	}
	for _, tc := range tests {
		t.Run(strings.ReplaceAll(fmt.Sprintf("%q", tc.tok), "/", "slash"), func(t *testing.T) {
			n, ok := generation(tc.tok)
			if n != tc.n || ok != tc.ok {
				t.Errorf("generation(%q) = (%d, %v), want (%d, %v)", tc.tok, n, ok, tc.n, tc.ok)
			}
		})
	}
}
