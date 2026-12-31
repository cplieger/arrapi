// Package wireday reads a day of a Sonarr or Radarr library answer.
package wireday

import "time"

// Day is a day of release. One that is missing, null or not to be read is the zero time:
// .NET writes a day in the calendar of the server's locale, such as 1403-02-31 under
// fa-IR, and that must not fail the whole library.
type Day struct{ time.Time }

// UnmarshalJSON never fails.
func (d *Day) UnmarshalJSON(b []byte) error {
	if d.Time.UnmarshalJSON(b) != nil {
		d.Time = time.Time{}
	}
	return nil
}
