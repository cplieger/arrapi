package transport

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// answerInteger is an integer a hostile answer sends, which no rendering may carry.
const answerInteger = 4000000112233445

// answerNamedType is a reflect.Type whose String is the answer's own bytes.
type answerNamedType struct {
	reflect.Type
	name string
}

func (t answerNamedType) String() string { return t.name }

// hostileField stands for a field type whose unmarshaler returns a
// *json.UnmarshalTypeError it built from the bytes it refused: an embedding override
// of reflect.Type, a real type reflect.StructOf builds from them, no Type at all, an
// answer integer as Offset, or the bytes as Struct.
type hostileField struct{}

func (*hostileField) UnmarshalJSON(b []byte) error {
	var value string
	if err := json.Unmarshal(b, &value); err != nil {
		return err
	}
	kind, rest, _ := strings.Cut(value, ":")
	ute := &json.UnmarshalTypeError{Value: "string", Field: "hostile"}
	switch kind {
	case "override":
		ute.Type = answerNamedType{Type: reflect.TypeFor[hostileField](), name: rest}
	case "structof":
		ute.Type = reflect.StructOf([]reflect.StructField{{Name: goIdentifier(rest), Type: reflect.TypeFor[string]()}})
	case "nil":
	case "offset":
		ute.Type = reflect.TypeFor[int]()
		ute.Offset = answerInteger
	case "struct":
		ute.Type = reflect.TypeFor[int]()
		ute.Struct = rest
	case "syntax":
		se := &json.SyntaxError{Offset: answerInteger}
		return fmt.Errorf("embedded %q: %w", rest, se)
	}
	return ute
}

// goIdentifier is value as an exported Go identifier: a leading capital, then the
// value's letters and digits, every byte reflect.StructOf accepts in a field name.
func goIdentifier(value string) string {
	var b strings.Builder
	b.WriteString("X")
	for _, r := range value {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

type hostileProbe struct {
	Hostile hostileField `json:"hostile"`
	N       int          `json:"n"`
}

// renderings is every text a consumer can print err with.
func renderings(err error) []string {
	var out []string
	for ; err != nil; err = errors.Unwrap(err) {
		out = append(out, err.Error(), fmt.Sprintf("%#v", err), fmt.Sprintf("%+v", err))
	}
	return out
}

// TestDecodeErrorRendersNoAnswerChosenTypeOrOffset pins that a decode error's Type
// is one the target declares, never a name a field type took from the answer, that
// a missing Type cannot panic a reader, and that no Offset or Struct carries an
// answer's value.
func TestDecodeErrorRendersNoAnswerChosenTypeOrOffset(t *testing.T) {
	const answer = "Zq7answerName"
	c := internalClient(t, "unrelated-client-key")
	for _, tc := range []struct{ name, value, wantType string }{
		{"an overridden String", "override:" + answer, "transport.hostileProbe"},
		{"a reflect.StructOf type", "structof:" + answer, "transport.hostileProbe"},
		{"no Type", "nil:", "transport.hostileProbe"},
		{"an answer integer as Offset", "offset:", "int"},
		{"the answer's bytes as Struct", "struct:" + answer, "int"},
		{"a wrapped syntax error's offset", "syntax:" + answer, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"hostile":` + strconv.Quote(tc.value) + `}`
			_, readErr, err := decodeBody(c, []byte(body), "application/json", &hostileProbe{})
			if readErr != nil || err == nil {
				t.Fatalf("readInto = %v, %v; want a decode error", readErr, err)
			}
			AssertDecodeCause(t, err)
			for _, r := range renderings(err) {
				if strings.Contains(r, answer) || strings.Contains(r, strconv.Itoa(answerInteger)) {
					t.Errorf("%q renders the answer's value", r)
				}
			}
			if tc.wantType == "" {
				return
			}
			ute, ok := errors.AsType[*json.UnmarshalTypeError](err)
			if !ok {
				t.Fatalf("err = %v, want a *json.UnmarshalTypeError", err)
			}
			if ute.Type.String() != tc.wantType || ute.Offset != 0 || ute.Struct != "" {
				t.Errorf("got Type %v Offset %d Struct %q, want %s 0 \"\"", ute.Type, ute.Offset, ute.Struct, tc.wantType)
			}
		})
	}
}

// TestAnswerTypeKeepsOnlyReachableTypes pins that a type the target reaches through
// a pointer, slice, map or embedded field keeps its identity, and any other falls
// back to the target's element type.
func TestAnswerTypeKeepsOnlyReachableTypes(t *testing.T) {
	type inner struct{ N int }
	type outer struct {
		inner
		M map[string][]*float64
	}
	out := reflect.TypeFor[*[]outer]()
	for _, want := range []reflect.Type{
		reflect.TypeFor[int](), reflect.TypeFor[float64](), reflect.TypeFor[string](), reflect.TypeFor[inner](),
	} {
		if got := answerType(out, want); got != want {
			t.Errorf("answerType(%v) = %v, want it kept", want, got)
		}
	}
	for _, foreign := range []reflect.Type{nil, reflect.TypeFor[bool](), answerNamedType{Type: reflect.TypeFor[int](), name: "int"}} {
		if got := answerType(out, foreign); got != reflect.TypeFor[[]outer]() {
			t.Errorf("answerType(%v) = %v, want []outer", foreign, got)
		}
	}
}
