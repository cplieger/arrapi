package wirenum

import (
	"fmt"
	"math"
	"slices"
	"testing"
)

func TestIDs(t *testing.T) {
	for _, tc := range []struct {
		name string
		list []int
		want []int
		one  int
	}{
		{"nothing", nil, nil, 0},
		{"an empty list", []int{}, nil, 0},
		{"a repeat", []int{41, 42, 41}, []int{41, 42}, 0},
		{"the single id alone", nil, []int{41}, 41},
		{"the single id listed", []int{41}, []int{41}, 41},
		{"the single id after the list", []int{42}, []int{42, 41}, 41},
		{"the lowest single id", nil, []int{1}, 1},
		{"a negative single id", nil, nil, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := IDs(tc.list, tc.one)
			if !slices.Equal(got, tc.want) || (got == nil) != (tc.want == nil) {
				t.Errorf("IDs(%#v, %d) = %#v, want %#v", tc.list, tc.one, got, tc.want)
			}
		})
	}
}

func TestBytes(t *testing.T) {
	for _, tc := range []struct {
		in   float64
		want int64
	}{
		{math.NaN(), 0},
		{math.Inf(-1), 0},
		{-1, 0},
		{0, 0},
		{0.4, 0},
		{0.5, 1},
		{1.5e9, 1_500_000_000},
		{1<<53 + 2, 1<<53 + 2},
		{float64(math.MaxInt64), math.MaxInt64},
		{1e20, math.MaxInt64},
		{1e308, math.MaxInt64},
		{math.Inf(1), math.MaxInt64},
	} {
		t.Run(fmt.Sprint(tc.in), func(t *testing.T) {
			if got := Bytes(tc.in); got != tc.want {
				t.Errorf("Bytes(%v) = %d, want %d", tc.in, got, tc.want)
			}
		})
	}
}
