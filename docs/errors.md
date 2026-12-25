# Errors and retries

This page lists the errors the clients of `sonarr` and `radarr` return, when a request is tried again and how the version of the server is found. It is for developers writing code that handles a failed call.

The requests go through [outbound](https://pkg.go.dev/github.com/cplieger/go/outbound), so most errors are its own. `rest` and `httpclient` below are its packages. Each error of a call has the method and the route in it, such as `GET /api/v5/series`, and `httpclient.IsTransient(err)` says whether trying again can help.

## Errors

| What happened | Error |
| --- | --- |
| A status that is not 2xx | `*rest.RefusedError` with a `*httpclient.StatusError` in it. `Code` is the status: 401 for a wrong key, 404 for a series Sonarr does not have where a call says so |
| A redirect that leads out of the address you gave, for a read | `*httpclient.RedirectRefusedError` |
| No connection, or one that broke off | what `httpclient` says of it; `httpclient.CauseOf(err)` names the cause, and `errors.Is(err, rest.ErrNotSent)` says that nothing was sent |
| Another app, or a version that is not read | `*rest.AnswerError` with `Field` `/appName` or `/version` |
| An answer neither server writes, such as a sign-in page, `null` for a list, or a series without its id | `*rest.AnswerError`, with the place in `Field` |
| An answer over 128 MiB | `*httpclient.ResponseTooLargeError` |
| A grab the server refused | `*arrapi.GrabError` with a `Reason` |
| An address `New` does not take | `rest.ErrAddress` |
| A key `New` does not take | `arrapi.ErrKey` |
| An id, a season or a GUID a call does not take, so nothing was sent | `arrapi.ErrArgument` |

Match a type with `errors.AsType` and a value with `errors.Is`.

Only an empty list is an empty list. If one row of a list lacks what it is known by (its id, or the path of a file or root folder), the whole call fails, since the row would otherwise look as if the server had it no more. A series without a TheTVDB number, or a movie without a TMDB number, is returned with 0.

## Checking an address and a key

`New` sends nothing. To try what somebody typed before you save it, make a client and call `Info`. `httpclient.WithMaxAttempts(1)` as an option gives the answer at once.

| Error | What to look at |
| --- | --- |
| `rest.ErrAddress` or `arrapi.ErrKey`, from `New` | the address or the key as it was typed |
| code 401 or 403 | the key |
| code 404 | the path in the address, such as `/sonarr` |
| `*rest.AnswerError` with `Field` `/appName` | which app the address belongs to |
| `*rest.AnswerError` with `Field` `/version` | the version: Sonarr 4 and 5 are read. A Sonarr 5 whose `/api/v5` a proxy hides is refused too |
| any other `*rest.AnswerError` | what answers there: often a sign-in page |
| anything else | the host, the port and the network |

## The version of the server

The first call asks `/api/v5/system/status` of a Sonarr and, after a 404, `/api/v3/system/status`. A Radarr is asked the second alone. The client keeps the answer for its other calls. It asks again:

- with every call of `Info`,
- in the next call after one that failed, for whatever reason.

An update in the middle of a call is an ordinary failed call, and the next one speaks to the new server. After its update Sonarr 5 goes on answering over `/api/v3`, where the numbers of any episode order look like the aired ones. `Series` and `SeriesByID` notice that and fail with the `Field` `/[]/seasonType` or `/seasonType`. The other calls do not, so call `Info` before each full reading, and again after it: if `Version`, `API` or `Started` differ, read again.

`SeriesByID`, `MovieByID` and `Poster` return false only for a 404 after which the same version still answers the question who it is. Any other 404 is an error.

## What is tried again

A read is tried three times in all, after:

- a 408 and every 5xx other than 501, 505, 506, 508, 510 and 511
- a network error that can pass, an answer that broke off included
- the end of your `http.Client`'s own `Timeout`, which bounds one try

The first wait is up to a second and each later one doubles, unless `Retry-After` sets it. The options of `New` change this. A 429 is tried again only with `httpclient.WithRateLimitRetry`. The end of the call's context ends everything: put the budget of the whole call there.

Rescans, grabs and searches for releases are sent once. A search asks every indexer of the server and can take minutes. Give it a client of its own, such as `sonarr.New(address, key, httpclient.New(5*time.Minute))`.

## Did the grab happen?

| Error of `Grab` | Meaning |
| --- | --- |
| none | the server has sent the release to its download client |
| `*arrapi.GrabError` | refused: nothing was grabbed. `GrabNotCached` asks for a new search, since the server keeps its results for 30 minutes |
| `rest.ErrNotSent` or `arrapi.ErrArgument` | nothing was sent |
| anything else | it may have happened. Look for the release in `Queue`, or for its `GUID` in `HistorySince`, before another try |

A 408 and every 5xx are in the last row: a proxy can write one, and so can a server that failed after it had passed the release on.

## Large libraries

Both servers send the whole library in one answer, which may have 128 MiB. By an estimate from their OpenAPI documents a movie takes about 6 KB, and a series 9 KB from Sonarr 4 and 15 KB from Sonarr 5. So there is room for about 20,000 movies, 14,000 series of Sonarr 4 or 8,500 of Sonarr 5. A larger library is a `*httpclient.ResponseTooLargeError` and never a part of the list.

## Watching requests

`httpclient.WithObserver` reports each try of a call and its end, with the status of a refusal, the cause, the duration and the wait before the next try. The question who answers is a call of its own there. A record never holds a header, a body or an address.
