// Package arrapi holds what its packages sonarr and radarr share: which server
// answered ([Info]), tags, file facts and the errors of their own. The clients are
// in those packages. They read Sonarr 4 over its API v3, Sonarr 5 over its API v5
// and Radarr over its API v3.
//
// The requests go through github.com/cplieger/go/outbound/rest, so its errors are
// this module's too. None shows the API key, the address, an argument or anything of
// an answer.
package arrapi
