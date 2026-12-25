package fixturegen

import "testing"

func TestHoldsNumberMatchesOnlyAWholeNumber(t *testing.T) {
	for _, tc := range []struct {
		body string
		want bool
	}{
		{"123", true},
		{"x 123,", true},
		{"1234 123", true},
		{"1234", false},
		{"0123", false},
		{"9123", false},
		{"a123", true},
		{"123a", true},
		{"x y 9123z", false},
		{"12", false},
	} {
		if got := holdsNumber(tc.body, "123"); got != tc.want {
			t.Errorf("holdsNumber(%q, 123) = %t, want %t", tc.body, got, tc.want)
		}
	}
}
