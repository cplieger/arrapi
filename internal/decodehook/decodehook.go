// Package decodehook lets internal/transport build an *arrapi.DecodeError, whose text
// fields and cut-JSON verdict are unexported, and internal/detect read that verdict;
// arrapi's init assigns New and CutJSON before any importer can call them.
package decodehook

// Fields is every value of one DecodeError.
type Fields struct {
	Err                                      error
	Method, Path, ContentType, Field, Reason string
	Status                                   int
	CutJSON                                  bool
}

// New returns the *arrapi.DecodeError holding f.
var New func(f Fields) error

// CutJSON reports the cut-JSON verdict of the *arrapi.DecodeError in err's chain;
// false when the chain holds none.
var CutJSON func(err error) bool
