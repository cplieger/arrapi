package transport

import (
	"errors"
	"net"
	"net/url"
	"strings"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/httpclient/v2"
)

// refusal is a validation error of New.
type refusal string

func (r refusal) Error() string { return string(r) }

// Is matches arrapi.ErrConfig.
func (refusal) Is(target error) bool { return target == arrapi.ErrConfig }

// The validation errors render neither the URL nor the key and wrap nothing that does.
const (
	errKeyEmpty    refusal = "arrapi: key is empty"
	errKeyAlphabet refusal = "arrapi: key may hold only letters, digits, '.', '_' and '-'"
)

// baseURLError is New's error for a base URL that httpclient.ParseBaseURL refuses.
type baseURLError struct{ err error }

func (e baseURLError) Error() string { return "arrapi: invalid base URL: " + e.err.Error() }

func (e baseURLError) Unwrap() error { return e.err }

// Is matches arrapi.ErrConfig.
func (baseURLError) Is(target error) bool { return target == arrapi.ErrConfig }

// errProxyWithHTTPClient refuses a proxy beside a caller's client: that client's
// transport would send around the proxy with nothing logged.
const errProxyWithHTTPClient refusal = "arrapi: WithProxy cannot be combined with WithHTTPClient, whose client brings its own transport: set the proxy on that transport instead"

// IsOptionConflict reports whether err is New's refusal of two options given together.
func IsOptionConflict(err error) bool { return errors.Is(err, errProxyWithHTTPClient) }

// IsKeyInvalid reports whether err is New's refusal of the key rather than of the URL.
func IsKeyInvalid(err error) bool {
	return errors.Is(err, errKeyEmpty) || errors.Is(err, errKeyAlphabet)
}

func validate(baseURL string, key masked.Secret) (*url.URL, error) {
	u, err := httpclient.ParseBaseURL(baseURL, httpclient.AllowPlaintext(true))
	if err != nil {
		return nil, baseURLError{err}
	}
	if strings.TrimSpace(key.Reveal()) == "" {
		return nil, errKeyEmpty
	}
	if !arrapi.ValidKey(key) {
		return nil, errKeyAlphabet
	}
	return u, nil
}

// DropUserinfo returns baseURL with its user name and password removed, baseURL
// unchanged when it carries none, and "" when it does not parse. The unchanged return
// keeps every link built from a base URL without user info byte-identical.
func DropUserinfo(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	if u.User == nil {
		return baseURL
	}
	u.User = nil
	return u.String()
}

// originOf renders scheme://host[:port] of u: no user info, and the port only when
// it is not the scheme's default; a nil u renders empty.
func originOf(u *url.URL) string {
	if u == nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	host := u.Hostname()
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		return scheme + "://" + net.JoinHostPort(host, port)
	}
	if strings.Contains(host, ":") {
		return scheme + "://[" + host + "]"
	}
	return scheme + "://" + host
}
