package radarr

import (
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestHistorySinceGivesItsWholeSecond answers as Sonarr 4.0.20.3014 was measured to: it
// compares the stored time with the asked one as text and sends whole seconds.
func TestHistorySinceGivesItsWholeSecond(t *testing.T) {
	stored := []string{
		"2026-12-01 11:59:58.9Z", "2026-12-01 11:59:59Z", "2026-12-01 11:59:59.5Z",
		"2026-12-01 12:00:00Z", "2026-12-01 12:00:00.0000001Z", "2026-12-01 12:00:00.4Z", "2026-12-01 12:00:01Z",
	}
	f := newFake().radarr(vRadarr)
	f.on("GET /api/v3/history/since", func(w http.ResponseWriter, r *http.Request) error {
		w.Header().Set("X-Application-Version", vRadarr)
		asked := strings.Replace(r.URL.Query().Get("date"), "T", " ", 1)
		var rows []string
		for i, at := range stored {
			if at >= asked {
				rows = append(rows, fmt.Sprintf(`{"id":%d,"eventType":"grabbed","date":"%sT%sZ"}`, i+1, at[:10], at[11:19]))
			}
		}
		_, err := io.WriteString(w, "["+strings.Join(rows, ",")+"]")
		return err
	})
	for _, from := range []time.Time{
		time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 1, 12, 0, 0, 900_000_000, time.UTC),
	} {
		recs, err := newClient(t, f).HistorySince(t.Context(), from)
		if err != nil {
			t.Fatal(err)
		}
		var got []int
		for i := range recs {
			got = append(got, recs[i].ID)
		}
		if want := []int{4, 5, 6, 7}; !slices.Equal(got, want) {
			t.Errorf("HistorySince(%s) = records %v, want %v", from.Format(time.RFC3339Nano), got, want)
		}
	}
}
