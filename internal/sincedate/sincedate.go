// Package sincedate turns a moment into the question that gets every history record from its
// second on. Sonarr and Radarr on SQLite keep a record's time as text with its fraction
// ("12:00:00.4Z"), compare it as text with the date they are asked for, and answer it in
// whole seconds. "." sorts before "Z", so a question for 12:00:00Z leaves out what
// happened within that second (measured on Sonarr 4.0.20.3014).
package sincedate

import "time"

// Start is the start of t's second: the earliest record a caller gets.
func Start(t time.Time) time.Time { return t.UTC().Truncate(time.Second) }

// Query is the date to ask for: a second before Start, whose own records the caller drops.
func Query(t time.Time) string {
	from := Start(t)
	if earlier := from.Add(-time.Second); earlier.Year() >= 1 { // .NET has no year 0
		from = earlier
	}
	return from.Format(time.RFC3339)
}
