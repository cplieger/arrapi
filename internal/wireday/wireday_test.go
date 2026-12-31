package wireday_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/cplieger/arrapi/v4/internal/wireday"
)

func TestDay(t *testing.T) {
	for in, want := range map[string]time.Time{
		`"2024-05-20T00:00:00Z"`: time.Date(2024, 5, 20, 0, 0, 0, 0, time.UTC),
		`null`:                   {},
		`"1403-02-31T00:00:00Z"`: {},
		`"2567-02-29T00:00:00Z"`: {},
		`""`:                     {},
		`7`:                      {},
	} {
		got := []wireday.Day{{}, {}}
		if err := json.Unmarshal([]byte("["+in+`,"2024-05-21T00:00:00Z"]`), &got); err != nil {
			t.Fatalf("%s fails the list: %v", in, err)
		}
		if !got[0].Equal(want) || got[1].Day() != 21 {
			t.Errorf("%s = %v, want %v and the next row read", in, got, want)
		}
	}
}
