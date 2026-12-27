package radarr

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/cplieger/arrapi/v4"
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
	for in, kind := range map[string]string{`{}`: "object", `["completed"]`: "array", `true`: "bool", `false`: "bool"} {
		var w radarrCommand
		err := json.Unmarshal([]byte(`{"id":1,"status":`+in+`}`), &w)
		te, ok := errors.AsType[*json.UnmarshalTypeError](err)
		if !ok {
			t.Errorf("decode status %s: %v, want a *json.UnmarshalTypeError (no server writes that kind)", in, err)
			continue
		}
		if te.Value != kind || te.Type != reflect.TypeFor[arrapi.CommandStatus]() || te.Field != "status" {
			t.Errorf("decode status %s: Value %q, Type %v, Field %q; want %s, arrapi.CommandStatus, status", in, te.Value, te.Type, te.Field, kind)
		}
	}
}
