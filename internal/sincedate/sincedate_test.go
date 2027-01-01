package sincedate

import (
	"testing"
	"time"
)

func TestQuery(t *testing.T) {
	paris := time.FixedZone("", 3600)
	for name, tc := range map[string]struct {
		in          time.Time
		query, from string
	}{
		"a whole second":  {time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC), "2026-12-01T11:59:59Z", "2026-12-01T12:00:00Z"},
		"within a second": {time.Date(2026, 12, 1, 12, 0, 0, 999_999_999, time.UTC), "2026-12-01T11:59:59Z", "2026-12-01T12:00:00Z"},
		"another zone":    {time.Date(2027, 1, 1, 1, 0, 0, 0, paris), "2026-12-31T23:59:59Z", "2027-01-01T00:00:00Z"},
		"a second later":  {time.Time{}.Add(time.Second), "0001-01-01T00:00:00Z", "0001-01-01T00:00:01Z"},
		"the zero time":   {time.Time{}, "0001-01-01T00:00:00Z", "0001-01-01T00:00:00Z"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Query(tc.in); got != tc.query {
				t.Errorf("Query = %s, want %s", got, tc.query)
			}
			if got := Start(tc.in).Format(time.RFC3339Nano); got != tc.from {
				t.Errorf("Start = %s, want %s", got, tc.from)
			}
		})
	}
}
