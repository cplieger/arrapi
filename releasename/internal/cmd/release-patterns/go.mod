module github.com/cplieger/arrapi/v4/releasename/internal/cmd/release-patterns

go 1.27.5

require (
	github.com/cplieger/arrapi/v4 v4.0.0-00010101000000-000000000000
	github.com/cplieger/forgeapi/v3 v3.0.0-dev.102
	github.com/cplieger/go/filesafe v1.3.0-dev.18
	github.com/cplieger/go/masked v1.1.0-dev.3
	github.com/cplieger/go/textsafe v1.2.0-dev.3
)

require (
	github.com/cplieger/go/httpcache v1.2.0-dev.20 // indirect
	github.com/cplieger/go/httpclient/v2 v2.0.0-dev.30 // indirect
	github.com/cplieger/go/jsonx/v2 v2.0.0-dev.2 // indirect
	github.com/cplieger/go/proxyrule v1.0.0-dev.1 // indirect
	github.com/cplieger/go/sealed/v2 v2.0.0-dev.16 // indirect
	github.com/cplieger/go/slogx v1.2.0-dev.6 // indirect
	github.com/cplieger/go/ssrf/v2 v2.0.0-dev.17 // indirect
	github.com/cplieger/go/urlform v1.3.0-dev.2 // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)

replace github.com/cplieger/arrapi/v4 => ../../../..
