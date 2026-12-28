package radarr

import (
	"encoding/json"
	"testing"
)

// A status outside the enum is written as a number (STJson.cs registers
// JsonStringEnumConverter with allowIntegerValues), so a number and null read "".
func TestCommandStatusTokenKeepsAString(t *testing.T) {
	for in, want := range map[string]string{
		`"completed"`:      "completed",
		`"compl\u0065ted"`: "completed",
		`"someFuture"`:     "someFuture",
		`""`:               "",
		`3`:                "",
		`-1`:               "",
		`1e999`:            "",
		`null`:             "",
	} {
		var tok commandStatusToken
		if err := json.Unmarshal([]byte(in), &tok); err != nil {
			t.Errorf("decode %s: %v, want no error", in, err)
			continue
		}
		if string(tok) != want {
			t.Errorf("decode %s = %q, want %q", in, tok, want)
		}
	}
}

func TestCommandStatusTokenOtherKindIsError(t *testing.T) {
	for _, in := range []string{`{}`, `["completed"]`, `true`, `false`} {
		var w radarrCommand
		err := json.Unmarshal([]byte(`{"id":1,"status":`+in+`}`), &w)
		if err == nil {
			t.Errorf("decode status %s: no error, want one (no server writes that kind)", in)
		}
	}
}
