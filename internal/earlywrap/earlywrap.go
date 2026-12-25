// Package earlywrap replaces http.DefaultTransport with a wrapper at init, as an
// instrumentation package does. It imports only net/http and its path sorts before
// github.com/cplieger/go, so Go initializes it before httpclient (Go spec, "Package
// initialization"). Only its own test imports it.
package earlywrap

import "net/http"

// Wrapper is the RoundTripper init puts in http.DefaultTransport.
type Wrapper struct{ Next http.RoundTripper }

// RoundTrip sends req through Next.
func (w Wrapper) RoundTrip(req *http.Request) (*http.Response, error) {
	return w.Next.RoundTrip(req)
}

func init() { http.DefaultTransport = Wrapper{Next: http.DefaultTransport} }
