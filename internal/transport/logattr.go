package transport

import "github.com/cplieger/arrapi/v4"

// LogError is the value of a record's error attribute for err: its kind's word, or with
// text set err itself, which leaves transport with its key redacted and its transport
// cause reduced.
func LogError(err error, text bool) any {
	if text {
		return err
	}
	return arrapi.KindOf(err).String()
}
