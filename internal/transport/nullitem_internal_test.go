package transport

import "testing"

func TestMayHoldNullItem(t *testing.T) {
	for data, want := range map[string]bool{
		`null`:              false,
		` null`:             false,
		`{"a":null}`:        false,
		`[null]`:            true,
		`[1, null]`:         true,
		"[\n null]":         true,
		`["nullnull",null]`: true,
		`{"a":"x"}`:         false,
		`{"a":"[null"}`:     true,
	} {
		if got := mayHoldNullItem([]byte(data)); got != want {
			t.Errorf("mayHoldNullItem(%q) = %v, want %v", data, got, want)
		}
	}
}
