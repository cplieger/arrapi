// Package noanswer marks an error of a request that got no whole answer.
package noanswer

import "errors"

// Err is what such an error matches with errors.Is.
var Err = errors.New("no whole answer")
