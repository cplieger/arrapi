# arrapi

[![Go Reference](https://pkg.go.dev/badge/github.com/cplieger/arrapi/v4.svg)](https://pkg.go.dev/github.com/cplieger/arrapi/v4) [![Go version](https://img.shields.io/github/go-mod/go-version/cplieger/arrapi)](https://github.com/cplieger/arrapi/blob/main/go.mod) [![Mutation](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/cplieger/arrapi/badges/mutation.json)](https://github.com/cplieger/arrapi/issues?q=label%3Agremlins-tracker)

arrapi gives your Go code typed clients for Sonarr and Radarr, and reads release names.

It replaces the requests, answer types, version checks and retries you would write around a Sonarr or Radarr server. It depends on [core](https://github.com/cplieger/go/tree/dev/core) and [outbound](https://github.com/cplieger/go/tree/dev/outbound) by the same author. It is licensed under Apache-2.0, apart from the `releasename/upstream` packages, which are GPL-3.0-or-later.

## Why use it

arrapi is built for Go tools that read a Sonarr or Radarr library and follow what happens in it, such as subtitle and release managers.

- It reads Sonarr 4 over its API v3 and Sonarr 5 over its API v5, finds out which one answers, and returns one set of types for both.
- It says in which order a series is numbered. A Sonarr 5 that can be reached over its old API v3 alone is refused, because there the numbers of any order look like the aired ones.
- An answer that is cut, foreign or lacks an id is an error and never an empty list. A series counts as gone only if the server itself says so.
- A failed read is tried again. A search for releases, a rescan and a grab are sent once, and a refused grab is told apart from one that may have happened.
- Tests check every field and every request against the OpenAPI documents of the servers.

Consider [golift/starr](https://github.com/golift/starr) if you need to edit media or reach Lidarr, Prowlarr or Readarr. Consider [devopsarr/sonarr-go](https://github.com/devopsarr/sonarr-go) or [radarr-go](https://github.com/devopsarr/radarr-go) if you want a generated client for every endpoint.

## Install

```sh
go get github.com/cplieger/arrapi/v4@latest
```

[Upgrading](docs/migrating.md) says what to change when you move from one version to the next.

## Usage

This example lists the series with the tag "anime" that are numbered in TheTVDB's aired order.

```go
ctx := context.Background()
c, err := sonarr.New("http://sonarr:8989", masked.NewSecret("your-api-key"), httpclient.New(30*time.Second))
if err != nil {
	log.Fatal(err)
}
info, err := c.Info(ctx) // checks the address and the key
if err != nil {
	log.Fatal(err)
}
fmt.Printf("Sonarr %s over API %s\n", info.Version, info.API)

tags, err := c.Tags(ctx)
if err != nil {
	log.Fatal(err)
}
series, err := c.Series(ctx)
if err != nil {
	log.Fatal(err)
}
anime := arrapi.TagIDs(tags, "anime")
for i := range series {
	s := &series[i]
	if arrapi.HasAnyTag(s.Tags, anime) && s.Order.Official {
		fmt.Printf("%s (TheTVDB %d)\n", s.Title, s.IDs.TVDB)
	}
}
```

Package `radarr` has the same shape: `radarr.New`, `Info`, `Movies` and so on.

The `http.Client` is yours: it decides about the proxy, the certificates and how long one try may take. `httpclient.New` from [outbound](https://pkg.go.dev/github.com/cplieger/go/outbound/httpclient) makes one that reads no environment variable. This one goes through the proxy of `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY`:

```go
proxy, err := httpclient.ProxyFromEnv(os.LookupEnv)
if err != nil {
	return err // names the malformed variable, never its value
}
c, err := sonarr.New(address, key, httpclient.New(30*time.Second, httpclient.WithProxy(proxy)))
```

## API

- `sonarr.New` and `radarr.New(address, key, client, opts...)` make a client. The options are those of outbound's `httpclient`, such as `WithMaxAttempts`, `WithBaseDelay`, `WithLogger` and `WithObserver`, and change how a read is tried again.
- `Info` asks the server for its version, its name and when it was started. It is also the check of an address and a key before you save them.
- `sonarr.Client` reads `Series`, `SeriesByID`, `Episodes`, `EpisodesWithFiles`, `EpisodeFiles`, `HistorySince`, `HistoryForSeries`, `Queue`, `Tags`, `RootFolders` and `Poster`. `radarr.Client` reads `Movies`, `MovieByID`, `HistoryForMovie` and the rest alike.
- `SeasonReleases`, `EpisodeReleases` and `MovieReleases` make the server search its indexers, and `Grab` takes one of the results. `RescanSeries` and `RescanMovie` make it look at the files again.
- `Series.WebURL` and `Movie.WebURL` link to the page in the server's web interface. `arrapi.TagIDs` and `arrapi.HasAnyTag` filter by tag.
- `upstream.Parse` (package `releasename/upstream`) reads a release or subtitle name with Sonarr's episode grammar for `releasename.Episode` and Radarr's movie grammar for `releasename.Movie` into a `releasename.Parsed` that holds what the name states: its source, release group, streaming service, cut, height, revision tokens, codec families and remux token. A height is read only where the name spells one or a frame size. The [package reference](https://pkg.go.dev/github.com/cplieger/arrapi/v4/releasename) documents each field. It runs the arrs' and TRaSH-Guides' selected patterns as published, plus spellings of its own: `BD720p`, a bare `bd720`, `bd1080` or `bd2160`, `640x480p` and `3840x2160p`, the height behind a cropped or 4:3 frame size (`1920x816` and `1440x1080` are 1080p), a disc with its region or country glued on (`R2DVD`, `JPBD`) and a remux token after a hyphen or a bracket (`BD-Remux`). It reads at most `releasename.MaxNameLen` bytes of a name. It never fails: a name nothing matched reads as the zero `Parsed`.
- `number.Read` (package `releasename/number`) returns what a name states about its season and episodes: episodes under a season, ranges, an absolute number, a season pack. It knows no app and holds none of Sonarr's patterns.

[Data types](docs/data-model.md) says what each server leaves out, and [Errors and retries](docs/errors.md) what each error means. The full reference is on [pkg.go.dev](https://pkg.go.dev/github.com/cplieger/arrapi/v4).

## How it protects the API key

- The key goes in the `X-Api-Key` header only, never in a query string.
- A read follows a redirect only below the address you gave. Everything that is sent once follows none.
- `Unencrypted` reports whether the key crosses a network in the clear, so your app can say so.
- The key is a `masked.Secret`, so printing or logging it renders `[redacted]`. No error shows the key, the address, an argument or anything of an answer.

[How arrapi protects the API key](docs/security-model.md) lists every rule.

## Unsupported by design

- Adding, editing or deleting media.
- Automatic searches, the command list, quality profiles, custom formats and other settings, the calendar and disk space.
- Sonarr 3, and Sonarr 5 over its old `/api/v3`.
- TheTVDB's aired numbers for a series in another order. Sonarr does not tell them.

## Documentation

- [Data types](docs/data-model.md), for episode orders, files, history, the queue and what each server leaves out.
- [Errors and retries](docs/errors.md), for code that handles a failed call or checks a connection.
- [How arrapi protects the API key](docs/security-model.md), for a security review.
- [Upgrading](docs/migrating.md), for what each version asks you to change.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).

## Disclaimer

This project is built with care and follows security best practices, but it is intended for personal / self-hosted use. No guarantees of fitness for production environments. Use at your own risk.

This project was built with AI assistance. The human maintainer defines architecture, supervises implementation, and makes all final decisions.

## License

Apache-2.0. See [LICENSE](LICENSE). The package `releasename/upstream` is GPL-3.0-or-later and holds code from Sonarr and Radarr under their GPL-3.0-only grant, and TRaSH-Guides' custom formats under the MIT License. See [releasename/upstream/LICENSE](releasename/upstream/LICENSE). Third-party attributions are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
