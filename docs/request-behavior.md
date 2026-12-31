# Request behavior

This page sets out how arrapi detects the server's API, sends, retries, bounds and reports every request. Read it if you tune retries and timeouts, pass your own `*http.Client`, run Sonarr or Radarr behind a reverse proxy, or log arrapi's errors.

## Construction

- `baseURL` is read with httpclient's `ParseBaseURL`, and `http` is allowed. It needs a host. A path is allowed, for a reverse proxy that serves the app under a sub-path, and a trailing slash is removed. The address of a page below `/settings`, `/system`, `/activity`, `/wanted` or `/add` works too, because people copy it together with the key: `http://sonarr:8989/settings/general` is taken for `http://sonarr:8989`, and a path in front of it stays. Any other path, such as `/series` or `/settings` alone, is read as the proxy's sub-path. A user name or password, a query, a fragment, and a path with `..` or `%2F` are refused.
- When `sonarr.New`, `radarr.New`, `sonarr.Check` or `radarr.Check` refuses the address, the error holds an `*httpclient.BaseURLError`. Its `Reason` is one word, such as `user_info`, `query` or `port`, for a settings page. No error renders a part of the URL, so a start-up log records no password. `Series.WebURL` and `Movie.WebURL` drop user info from the base URL you pass them.
- The API key must not be empty or only whitespace, and may hold only letters, digits, `.`, `_` and `-`. A key Sonarr or Radarr generates is 32 hex digits and always passes. A key you set by hand (`Sonarr__Auth__ApiKey`, `Radarr__Auth__ApiKey` or `ApiKey` in `config.xml`), which the server accepts as written, must use only these characters, or `New` refuses it. `arrapi.ValidKey` answers the same question before you save a key. `sonarr.New` and `radarr.New` return an error instead of a client when a check fails. The error names the rule, never the URL or the key, and `errors.Is(err, arrapi.ErrConfig)` is true for it.
- `New` sends no request and starts no goroutine. The first call detects the API.
- The key is a `masked.Secret` (`github.com/cplieger/go/core/masked`), so a URL variable and a key variable cannot be swapped without a compile error. arrapi reveals it only to validate it, to set the `X-Api-Key` header and to match it for redaction. Every printer that reaches its methods renders `[redacted]`, or the empty string for the zero `Secret`, which `New` refuses as an empty key. `fmt` printing a struct's unexported field that holds one finds an address or masked bytes, never the key.
- `WithObserver` is the one arrapi signature that takes or returns an httpclient type: it takes an `httpclient.Observer` from `github.com/cplieger/go/httpclient/v2` ([Observing calls](#observing-calls)). arrapi reports status, size, decode and redirect failures in its own types. An httpclient type can still be reachable inside an error arrapi returns: a refused address holds an `*httpclient.BaseURLError`, a proxy failure can hold an `*httpclient.ProxyConnectError` ([Outbound proxy](#outbound-proxy)), and an error your `CheckRedirect` or your transport returns can stay reachable ([Errors](#errors)). A client you do not observe, with no proxy and no redirect policy or transport of yours, needs no httpclient import.

## Detection

arrapi reads three server shapes:

| Server | API arrapi reads |
| --- | --- |
| Sonarr 4 | `/api/v3` |
| Sonarr 5 and later (experimental until Sonarr 5 has a stable release) | `/api/v5` |
| Radarr | `/api/v3` |

A Sonarr 5 reachable only through `/api/v3` is refused. Its `/api/v3` reports each series in the series' own episode order as if it were TheTVDB's aired order, so a Sonarr 4 reader would read wrong season and episode numbers there.

Detection starts with `GET /api`, which names the API generations the server announces. When that answer decodes and names a well-formed current generation, arrapi reads that generation's status path, `GET /api/<current>/system/status`, which names the application and its version. The status paths decide instead in two cases: `/api` answers 404, or it answers 200 with a body that names no well-formed current, whether that body is over its cap, does not decode or decodes without one. Then a Sonarr client tries `/api/v5/system/status`, then `/api/v3/system/status` only after the first ends on a 404, and a Radarr client tries `/api/v3/system/status`.

Any other failure of `/api` ends the detection, and so does a 404 to any probe that carries another server version's header, which is a version change rather than a missing path. Once a header has set the version the run expects ([How arrapi uses `X-Application-Version`](#how-arrapi-uses-x-application-version)), a later answer that names another version can end the detection before the next probe is sent. Each request can retry within its call's budget.

A detection fails with an `*arrapi.UnsupportedAPIError` when the server answers but cannot be read. Its `Reason` says what to fix, and each [`UnsupportedReason`](https://pkg.go.dev/github.com/cplieger/arrapi/v4#UnsupportedReason) doc comment states exactly when detection gives it:

| Reason | Fix |
| --- | --- |
| `ReasonV5Unreachable` | let `/api/v5` through the reverse proxy |
| `ReasonNoVersionHeader` | let `X-Application-Version` through the reverse proxy |
| `ReasonNotAPI` | fix the base path in the URL, or what answers at it |
| `ReasonDamagedAnswer` | look at the server and any proxy in front of it |
| `ReasonWrongApp` | point the URL at the right application |
| `ReasonUnsupportedVersion` | run Sonarr 4 or 5 |
| `ReasonUnknownGeneration` | update arrapi |

The type's doc comments say which error `Err` holds and which server text stays in `App`, `Version`, `Current` and `Deprecated` rather than in the error's text, which names the fix in arrapi's own words. The status path of an announced generation arrapi does not read appears as `/api/{current}/system/status` in every error, log record and observer report the detection makes, while the request goes to the real path.

Any other answer to a detection request is returned as it came. A 401 is a 401 `*arrapi.StatusError`, and a URL where every detection request answers 404 gives a 404 `*arrapi.StatusError`.

`Info` runs a fresh detection every time, sends one attempt per request and ends with your context's deadline, or after 5 seconds without one, so it suits a connection test. `Pin` also detects fresh, under the read budget ([Reads from one server version](#reads-from-one-server-version)). Every other call uses the client's current detection, or detects first when it has none.

## Connection check

`sonarr.Check` and `radarr.Check` test a URL and key a setup form has not saved. Each validates them as `New` does, runs the detection `Info` runs (one attempt per request, until your context's deadline or for 5 seconds without one) and returns the same `Info`. It sends nothing beyond the detection, keeps no client, and closes its connections unless you passed `WithHTTPClient`. `WithMaxAttempts`, `WithBaseDelay` and `WithTimeout` have no effect on it.

A failure is an `*arrapi.CheckError`. Its `Reason` says what to fix, and `errors.Is` and `errors.As` reach the failure it met. [`CheckReason`](https://pkg.go.dev/github.com/cplieger/arrapi/v4#CheckReason)'s doc comments state which failures give each reason and the order a check tries them in:

| `Reason` | What to check |
| --- | --- |
| `CheckKey` | the API key, or a sign-in proxy that answers 401 |
| `CheckBasePath` | the base path in the URL |
| `CheckURL` | the URL's scheme, host and port, the network path to the server, or a sign-in page on another origin |
| `CheckWrongApp` | which application the URL points at |
| `CheckUnsupported` | the server's version or announced API generation, or a reverse proxy hiding `/api/v5` or `X-Application-Version` |
| `CheckNotArrAPI` | what answers at the URL: its base path, or a sign-in page in front of it |
| `CheckServer` | the server and any proxy in front of it |

[`sonarr.Check`](https://pkg.go.dev/github.com/cplieger/arrapi/v4/sonarr#Check)'s doc comment says when it returns an error other than a `CheckError`.

## How arrapi uses `X-Application-Version`

Sonarr and Radarr put an `X-Application-Version` header on the answers their API controllers write under `/api`. An error their exception handler writes, such as their own 500s, can come without it, and so can a proxy's error page. arrapi compares the header of every data and command answer with the version the client detected before it reads the body. Detection's probes are the exception: arrapi decodes a probe's successful answer without the header, and [`UnsupportedReason`](https://pkg.go.dev/github.com/cplieger/arrapi/v4#UnsupportedReason) gives the order in which it then judges a status answer, the header among its checks.

The first well-formed version header a detection run sees, one on a redirect included, sets the version the run expects. A later answer whose header names another version ends the detection before any status is decoded, though arrapi can still drain that answer's body or keep it as an error answer's.

- An answer from another version is never decoded, and it ends the client's detection. When its attempt and detection budgets allow, the read then goes on within the same call with a detection that names the new server, as [Retries](#retries) describes. Otherwise it returns an `*arrapi.ServerChangedError`, and a later call detects. After an in-place upgrade from Sonarr 4 to Sonarr 5, the next answer carries the 5.x header and the read can move to `/api/v5`.
- A successful answer without the header is refused: see [`ReasonNoVersionHeader`](https://pkg.go.dev/github.com/cplieger/arrapi/v4#ReasonNoVersionHeader). It ends the client's detection too, because Sonarr and Radarr send the header with every success, so something else answered. The next call detects and says what it found, such as a web page.
- An error answer without the header becomes an `*arrapi.StatusError`. It says nothing about the server's version, so the client keeps its detection. If a proxy starts to answer the API path arrapi uses with an error page of its own, for example after a change to its rules or a move to another major version of Sonarr, every read fails with that error. Call `Info`, which makes the client look again.

A detection stays in use until an answer names another version or a success carries none. A failed detection, such as a failed `Info`, changes nothing by itself.

A different server that sends the identical version string cannot be told apart by any answer.

## Retries

One call sends at most `WithMaxAttempts` attempts (default 3) for its own request, wherever they go, and runs at most one detection.

- A 408, a 429, or a 5xx other than 501, 505, 506, 508, 510 and 511 is retried on the same detection, whether or not it carries the header.
- A transient transport error, such as a refused connection, a reset, a per-attempt `WithTimeout` expiry or a proxy's refusal of the tunnel with a 5xx other than 501, 505, 506, 508, 510 and 511, is retried on the same detection.
- When an answer shows another server version, or another call's answer did so before this attempt left, a read moves to a detection installed since, or detects when the call has not detected yet. Otherwise it returns an `*arrapi.ServerChangedError`.
- Any other 4xx, a 501, 505, 506, 508, 510 or 511, and a transport error that is not transient, fail at once.
- The wait before a retry is the answer's `Retry-After`. After a transport or body-read error, it is the first `httpclient.RetryAfterHint` in the error's chain, so a zero hint hides one deeper down. Either wait is capped at 60 seconds. Without one it starts at `WithBaseDelay` (default 1s), doubles after each retry and is drawn at random between half and all of the current delay. A read that moves because an answer named another server version waits nothing.
- When the wait would outlast your context's deadline, the call ends at once with the failure of its last attempt, such as a refused connection or the 503, and not with the deadline.

## Logging

arrapi writes these `slog` records, each labeled `arrapi`:

| Message | Level | When |
| --- | --- | --- |
| `arrapi.request.retrying` | Debug | before each retry, with `attempt`, `max`, `delay`, `fresh`, `app`, `path`, `status` and `error` |
| `arrapi.request.recovered` | Debug | when a retried call succeeds, with `attempts` |
| `arrapi.request.exhausted` | Warn, or Debug under `WithMaxAttempts(1)` | when the budget ends a call, with `attempts`, `bound` (`attempts`, `detection` or `deadline`), `app`, `path`, `status` and `error` |
| `arrapi.command.id_unknown` | Warn | when the server accepted a search command and its answer gave no id, with `app`, `detail`, `path` and `error` ([Commands](#commands)) |
| `arrapi.server.detected` | Debug | after each detection, with `app`, `version`, `api` and `deprecated` |
| `arrapi.server.changed` | Info | when an answer names another version, with `app`, `from` and `to` |

Without `WithLogger`, the records go to the logger that `slog.Default()` is when they are written, so your app may set it after `New`. arrapi writes no other log lines. No record carries the key. `path` is the request path without its query, and `status` is the HTTP status of an error answer, absent when the failure had none. `version` is the answer's `X-Application-Version`, and `from` and `to` are the old and the new version: each is digits and dots, with the key redacted as in error text.

By default no record carries free text the server sent: beyond the version header above, every attribute is arrapi's own. The `error` attribute is the word of the error's kind, such as `transient` or `no_answer` ([Kinds of errors](#kinds-of-errors)).

`WithLoggedErrorText(true)` makes `error` the error itself instead, and the handler decides how to render it. [`sonarr.WithLoggedErrorText`](https://pkg.go.dev/github.com/cplieger/arrapi/v4/sonarr#WithLoggedErrorText) says what that value can hold. The errors arrapi returns are the same with or without it.

## Observing calls

`WithObserver(o)` takes an `httpclient.Observer` and reports every call arrapi makes to it: one `httpclient.Attempt` per attempt, in order, then one `httpclient.Outcome` for the call. One call is one read, one command, one interactive release search or one detection probe, so a detection reports a call per arm it walks, and a health screen counting outbound calls counts them. A call that never begins an attempt reports nothing, not an `Outcome` with no attempt: a read whose detection fails reports that detection's probes and no call of its own, and so does a call an argument check ends before any request, a `Check` that refuses the URL or the key included.

arrapi runs its own retry loop above your `*http.Client`, because which outcomes are worth another attempt is Sonarr and Radarr knowledge: see [Retries](#retries). So an observer installed on a transport of your own, through `httpclient.TransportConfig.Observer`, sees each HTTP try as a call of its own with no retry: a 503 arrapi retried twice reads there as three failed calls. `WithObserver` is the seam that pairs them.

- `Attempt.Number` counts within the arrapi call: 1 for its first attempt, 2 for the retry after it. A call that moves to another detection goes on counting.
- `Outcome.Attempts` is how many attempts the call began, whether or not an `Attempt` func is set, so a command or an interactive search that reaches its attempt reports 1. An attempt arrapi refused because its detection went stale before the request left counts too, without spending the retry budget: a read refused that way moves to another detection and sends, so its `Attempts` can be higher than `WithMaxAttempts`.
- `Attempt.Wait` is the sleep arrapi starts before its next attempt. It is zero when the call ends on that attempt, and zero as well when arrapi sends the next attempt with no sleep, as a read does after another version answered. So a zero `Wait` does not mark a call's end: the `Outcome` is what delimits a call. An attempt whose wait your context cuts short keeps it, and the `Outcome` carries the context's error.
- `Attempt.Status` is the status of the failure answer the attempt ended on. It is zero for an attempt that got no failure answer: one that succeeded, one whose accepted answer's body failed to read, decode or fit its cap, and one that got no answer, as it is for `httpclient.Do`.
- `Attempt.RetryAfter` is the wait that answer or the attempt's error asked for, capped at 60 seconds, and zero when nothing asked for one. An error from your own transport can ask for a wait with no answer at all.
- `Attempt.Err` is the error that attempt ended on, and `Outcome.Err` the error the call ended on, which can also come from a fresh detection the call ran or from your context. Both are errors as arrapi returns them: their transport cause has passed through `httpclient.LogSafeError`, so no `*url.Error` prints the request URL, and the key is redacted from them as from every error ([Errors](#errors)). The method you called can return the call's error as it came, wrap it, or replace it with one that does not reach it: with `ReasonV5Unreachable`, the status probe that answered 404 reports its own 404 `*arrapi.StatusError`, and the `*arrapi.UnsupportedAPIError` the method returns carries no `Err`, so `errors.As` does not reach that 404 from it.
- `Attempt.Cause` is `httpclient.CauseOf` of the attempt's transport, body-read or redirect-refusal error, read before the key is redacted ([Errors](#errors)). When the attempt's own bound has ended and your context has not, arrapi first adds its per-attempt timeout mark. It classifies the error as your transport returned it, so a fact your wrapper carries above a nested `*url.Error` counts. A refused redirect never gets the mark.
- A command's record carries its verdict in the error rather than in a field of its own: `errors.Is(Attempt.Err, arrapi.ErrCommandNotSent)` and the same question on `Outcome.Err` answer as the method's error does, as does `arrapi.ErrCommandOutcomeUnknown` ([Commands](#commands)). No record field holds the verdict.

An attributed 404 to a by-id read is a success: the item is gone, not the call. So is a probe arrapi refused after reading the answer: a wrong `appName`, a missing `X-Application-Version`, a status body naming no application or version, and a generation arrapi does not read. Each is judged on an answer the probe accepted, so each reports a call with no error and no status, while `Info`, `Check` or the read that detected returns an `*arrapi.UnsupportedAPIError`. So a health screen needs the methods' errors as well as `Outcome.Err`.

The funcs run on the goroutine that made the call, outside any lock, so they must return quickly and must not call back into the client. An attempt is reported once arrapi knows whether another follows it, so the record of an attempt arrapi retried arrives after that attempt's wait rather than as it ended, and the `Outcome` arrives as the call returns. Concurrent calls report concurrently, and a read that detects mid-call reports that detection's probes as calls of their own, interleaved with its own records, so a func that keeps state must synchronize. A nil func is skipped and the zero `Observer` reports nothing.

Setting it does not touch an observer you installed on your own transport: dropping that one is yours to do, and arrapi disabling a seam you installed would be worse than counting twice.

## Timeouts

- A deadline on your context is the total budget across every attempt and wait, used as-is.
- When an answer stops coming in the middle of its body, the attempt ends after 30 seconds without a byte, and a read is tried again. An interactive search is not, because it asks every indexer anew. A long answer that keeps coming is not cut. A client you pass with `WithHTTPClient` sets such a bound itself, for example with httpclient's `StallTimeout`.
- When a server sends an error's status and then hangs, arrapi waits one second for the body and returns the error without its text. After an accepted command whose answer nobody needs, it waits no longer either. A grab's refusal is read to its end, because its text gives the reason.
- When your context has no deadline, `WithTimeout` (default 120s) bounds each attempt, including the decode of its body. The attempt count then bounds the total.
- A zero or negative `WithTimeout` or `WithBaseDelay` falls back to its default.
- `Info` and `Check` end with your context's deadline, or after 5 seconds without one.

## Commands

The commands are `RescanSeries`, `SeriesSearch`, `SeasonSearch` and `EpisodeSearch` on `sonarr.Client`, `RescanMovie` and `MoviesSearch` on `radarr.Client`, and `Grab` on both. Each runs a fresh detection, then sends its command once. They never retry and never follow a redirect, because Go turns a `POST` answered with a 301, 302 or 303 into a `GET`, whose 2xx would read as the command's success.

- Any 2xx that carries the detected version is success.
- [`arrapi.ErrCommandNotSent`](https://pkg.go.dev/github.com/cplieger/arrapi/v4#ErrCommandNotSent) and [`arrapi.ErrCommandOutcomeUnknown`](https://pkg.go.dev/github.com/cplieger/arrapi/v4#ErrCommandOutcomeUnknown) say whether the server may have run a failed command; each one's doc comment lists the failures that give it. If the `Transport` of a client of your own is not an `*http.Transport`, a command counts as not sent only when yours sends through `httpclient.WitnessSend`.
- A redirect answer is an `*arrapi.StatusError` with its 3xx code. Sonarr answers 307 to a URL that lacks its base path, so a command through such a URL fails while reads follow the redirect.
- An argument a command refuses, such as a series id below 1 or an empty id list, returns an error before any request, the detection included.

A search command returns the id of the command that runs it, read from the server's answer. When an equal command is already queued or running, the server answers with that command, so you get its id. The id is best-effort: once the server has accepted the command, an answer arrapi cannot read, one over 1 MiB, or one with no id of 1 or more returns id 0 with a nil error. arrapi then logs one `Warn` record, `arrapi.command.id_unknown`, with the app, the path and the cause, as [Logging](#logging) describes. An error there could make you send a search, and the grab it can make, twice.

A 2xx says the server queued the command, not that the item exists. Sonarr accepts a series id it does not hold and fails that command when it runs; Radarr skips a movie id it does not hold. Sonarr records a grab a search makes with the release source `arrapi.SourceUserInvokedSearch`.

`Grab(ctx, guid, indexerID)` asks the server to grab one release from an interactive search it ran in the last 30 minutes, through its own download client and history. A refusal the server explains in its own words is an `*arrapi.GrabError` whose `Reason` says why:

- `arrapi.GrabNotCached`: a 404, the release left the server's 30-minute search cache. Search again.
- `arrapi.GrabUnmapped`: a 404, the server could not map the release onto a series and its episodes, or onto a movie.
- `arrapi.GrabUnavailable`: a 409, the server could not get the release from the indexer.

A `*GrabError` wraps the refusal's `*arrapi.StatusError`, so `errors.As` reaches its code and message. The sentence is read from the answer as the server sent it, before the key is redacted and whatever the 512-byte cap on `Message`, when its body is at most 64 KiB. Sonarr 5 follows the 409 sentence with its download error, which can quote the release's magnet link, so arrapi replaces the `Message` and `Body` of every failure answer to a grab from the first magnet link to the end with `[***]`, also when `Body` writes the scheme with JSON escapes: the link's tracker URL can carry a passkey, and the refused link can hold a space, a quote or a line break, so no character reliably marks where it ends. Any other refusal, such as a proxy's 404 or a 409 the server gives for another cause, is a plain `*arrapi.StatusError`. Sonarr 4 and Radarr send these refusals without the version header, so `Attributed` is false on them, and the server's sentence is what classifies them. A refusal from another server version is an `*arrapi.ServerChangedError`, never a `*GrabError`.

## Release searches

`SeasonReleases` and `EpisodeReleases` on `sonarr.Client`, and `MovieReleases` on `radarr.Client`, run the server's interactive search, which queries every indexer the server has enabled. Each runs a fresh detection, then sends the search once. Each search opens a new connection, so Go's own HTTP client does not send it again either when the connection breaks before the answer. Only an HTTP/2 server that refuses the request unprocessed gets it a second time, and a redirect to the same origin is followed ([Redirects](#redirects)). No answer is retried, and an answer from another server version is an `*arrapi.ServerChangedError`, not a search sent again there. Call again to search again.

- A search can take minutes. Each attempt ends at your context's deadline, else at `WithTimeout` (default 120s), so pass a deadline when the server's indexers are slow.
- The answer is read up to the list cap ([Size limits](#size-limits)).
- The server keeps each result for 30 minutes, the window in which `Grab` can name it by its `GUID` and `IndexerID`.
- An argument a search refuses, such as a movie id below 1, returns an error before any request.

## Your own HTTP client

`WithHTTPClient(c)` sends every request, detection included, through copies of `c` whose `Transport` wraps the one in `c`, so arrapi sees every answer and every redirect. Your client keeps its connection pool, `Jar` and `Timeout`.

- A [release search](#release-searches) goes out on a new connection, through a copy of your `*http.Transport` with keep-alives off. A `c.Transport` of another type is used as it is, so it decides whether a search is sent again when its connection breaks.
- Reads keep the [redirect rules](#redirects) of the default client whatever `c.CheckRedirect` allows, so the key never follows a redirect to another origin. `c.CheckRedirect`, when set, runs after them and can refuse more. Commands follow none.
- `c.Transport` must not follow redirects itself, as the `http.RoundTripper` contract requires. A transport that does hides a redirect from arrapi and can turn a command into a `GET` that reads as success.
- arrapi's `WithTimeout` still bounds each attempt when your context has no deadline.

`WithHTTPClient` is also how you share a connection pool, pin a CA with `httpclient.CATransport`, or inject a test client.

## Outbound proxy

arrapi reads no proxy from the environment: without `WithProxy`, the default client dials Sonarr or Radarr directly, even when `HTTP_PROXY` or `HTTPS_PROXY` is set. `WithProxy(fn)` sends the default client's requests, detection and `Check` included, through the proxy `fn` returns for each request, as `http.Transport.Proxy` does. A `nil` URL from `fn` dials that request directly, and a `nil` `fn` is the same as leaving the option out. `New` and `Check` refuse a non-nil `WithProxy` beside `WithHTTPClient`, because your client's transport would send around the proxy. The error names both options. Set the proxy on your own transport instead. `WithProxy(nil)` beside `WithHTTPClient` is accepted.

An app that takes its proxy from `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` reads them once at start and passes the result:

```go
proxy, err := envx.Proxy(httpclient.ProxyFunc) // github.com/cplieger/go/core/envx
if err != nil {
	return err // a malformed value; the error names the variable, not its value
}
c, err := sonarr.New(baseURL, key, sonarr.WithProxy(proxy))
```

The redirect rules, the key redaction and the size limits hold the same through a proxy. A proxy sees the `X-Api-Key` header of every request to an `http` base URL. To an `https` base URL it sees only the host and port of the tunnel arrapi opens through it.

When the proxy refuses that tunnel, the error holds httpclient's `*ProxyConnectError`, from `github.com/cplieger/go/httpclient/v2`. `httpclient.ProxyConnectErrorOf(err)` returns it, or a copy built on each call, so compare its reason, never its pointer. Its `ProxyConnectReason()` is `httpclient.ProxyAuthRequired` for a 407, `httpclient.ProxyUnavailable` for a 5xx other than 501, 505, 506, 508, 510 and 511, and `httpclient.ProxyRefused` for any other answer. Its text names neither the proxy, its login nor its answer. A `ProxyUnavailable` refusal is retried as [Retries](#retries) describes, and the others fail at once. A SOCKS5 proxy's refusal gives the same error: `ProxyAuthRequired` for a refused login or no login method the proxy accepts, `ProxyUnavailable` for a failure on the proxy's side (replies 01 and 03 to 06), which is retried, and `ProxyRefused` for any other reply. A proxy arrapi cannot reach, or a proxy that closes the connection before the tunnel is up (an `https` proxy's TLS close_notify aside), gives the same error with `ProxyDialFailed`, `ProxyLookupFailed` or `ProxyTLSFailed`, retried as a direct connection's failure would be; a hand-set key that is a word of that failure's text gives the dial failure without the `*ProxyConnectError`, as [Errors](#errors) says, though arrapi still retries it and reports its cause as it would with the type. To an `http` base URL the proxy forwards each request, so its 407 or 503 is an ordinary `*arrapi.StatusError`.

## Redirects

Every request carries the `X-Api-Key` header and a `User-Agent` that names arrapi. Go forwards `X-Api-Key` across a redirect, because `net/http` withholds only the headers it treats as sensitive, such as `Authorization` and `Cookie`. So every read, through the default client or your own, follows a redirect only to the same origin, the same scheme, host and port:

- A redirect to another host or another port is refused, so the key never reaches another origin. The error reads `arrapi: <path> redirect to another address refused`, and the `Origin` of the [`*arrapi.RedirectRefusedError`](https://pkg.go.dev/github.com/cplieger/arrapi/v4#RedirectRefusedError) names that address. The text leaves it out, because the server chose it.
- A redirect from `http` to `https` on the same host is refused too. The error says to change the URL to `https` and to check its port, and its `URL` field holds the URL to configure, base path included, for example `https://sonarr.example:8989/sonarr`.
- A redirect from `https` to `http` is refused, so a redirect never moves the key off an encrypted connection. An `http` base URL sends it unencrypted from the first request.
- At most 5 redirects are followed. The 6th fails with `arrapi: <path> stopped after 5 redirects`.

Every refusal by these rules is an `*arrapi.RedirectRefusedError` you can match with `errors.As`. Its `Reason` is `arrapi.RedirectOtherOrigin`, `arrapi.RedirectHTTPSUpgrade` or `arrapi.RedirectTooMany`. A scheme is part of an origin, so the refused downgrade from `https` to `http` reads as `arrapi.RedirectOtherOrigin`.

Its fields are described at [`RedirectRefusedError`](https://pkg.go.dev/github.com/cplieger/arrapi/v4#RedirectRefusedError). A hop your `CheckRedirect` refuses ends the call with arrapi's request error, through which `errors.Is` and `errors.As` can reach yours; the key redaction under [Errors](#errors), and the removal of a `*url.Error` your error wraps, can hide it. A `CheckRedirect` that returns `http.ErrUseLastResponse` makes the redirect the answer, read as an error answer.

A read follows a redirect a reverse proxy writes without `X-Application-Version` when the rules above allow it, and judges the answer at its target. A refused redirect is returned at once.

## Size limits

Each response body is read up to a cap:

| Response | Cap |
| --- | --- |
| The library, from `Series` or `Movies` | 1 GiB, and 1 MiB for each series or movie |
| Any other list, such as episodes, `HistorySince`, `HistoryForSeries` or `HistoryForMovie` | 64 MiB |
| A single object, such as a series by ID, or a detection answer | 1 MiB |
| A cover file from `MediaCover` | the `limit` you pass |
| The body kept on a `*StatusError` | 64 KiB |
| A body arrapi discards, read only to reuse the connection | 2 KiB |

`Series` and `Movies` decode the answer one series or movie at a time, so a large library costs memory for what you get, not for the answer. Every other answer is read whole and then decoded. An answer is all or nothing either way: one series or movie that does not decode fails the call.

`Queue` reads `/queue/details`, which answers the whole queue as one list under the list cap. The paged `/queue` is not used, because the server re-sorts the queue between pages as downloads progress, so a paged read can miss an item.

An accepted body over its cap returns an `*arrapi.ResponseTooLargeError` with the request path and the limit, and is never truncated and decoded. The exceptions are a search command's answer, which gives id 0 ([Commands](#commands)), and an error answer, whose body a `*StatusError` keeps cut.

`MediaCover` accepts a file only when its `Content-Type` is the media type its extension names, parameters and ASCII case aside; a type holding any other byte, such as a dotted capital I, is refused. Sonarr and Radarr pick that type from the extension, so any other type, such as a proxy's HTML page, returns an `*arrapi.DecodeError` naming the type arrapi expected. An empty file is a `*arrapi.DecodeError` too. When a resized file such as `poster-250.jpg` is missing or empty, the server answers with the full-size `poster.jpg`, which can be larger than the limit you chose for the resized one.

## Errors

### Kinds of errors

`arrapi.KindOf(err)` sorts every error arrapi returns into one kind, for a caller that wants to know what to do next. Its `String()` is a word for a log field. When you need more than the kind, `errors.As` reaches the error's own type.

| Kind | Word | The call failed because |
| --- | --- | --- |
| `KindOutcomeUnknown` | `outcome_unknown` | a command may have run, and its outcome is not known ([Commands](#commands)) |
| `KindNotSent` | `not_sent` | a command certainly did not run |
| `KindCanceled` | `canceled` | you canceled it |
| `KindChanged` | `changed` | the server behind the URL changed, or its version is no longer confirmed. A later call checks it again. A `sonarr.Pinned` stays on its version, so take a new `Pin` for another one |
| `KindNotAPI` | `not_api` | no Sonarr or Radarr answers at this address |
| `KindUnsupported` | `unsupported` | the server answers, but this client cannot read it. The `Reason` of the `*arrapi.UnsupportedAPIError` says what to repair |
| `KindRedirect` | `redirect` | the server redirects to another address, or too often ([Redirects](#redirects)) |
| `KindRefused` | `refused` | the server refused a grab, or answered a status that no row below names. A 404 without `X-Application-Version` is one, because a proxy answers it like that, and so does Sonarr at times |
| `KindUnauthorized` | `unauthorized` | the server answered 401 |
| `KindForbidden` | `forbidden` | the server answered 403 |
| `KindNotFound` | `not_found` | Sonarr or Radarr itself answered 404 |
| `KindRateLimited` | `rate_limited` | the server answered 429 |
| `KindTransient` | `transient` | the server answered another status that a later call can get past, such as 503 |
| `KindBadAnswer` | `bad_answer` | the answer does not decode, or it is over its [size limit](#size-limits) |
| `KindNoAnswer` | `no_answer` | the server gave no whole answer: the connection failed or broke off, your proxy refused, or a deadline passed |
| `KindUnknown` | `unknown` | of anything else, such as an argument arrapi refused |

A status can come from a proxy in front of the server. So `KindNotFound` never says that an item is gone: `SeriesByID` and `MovieByID` say that with `false` and no error.

An error can hold several of these. A command that may have run, for example, can also hold a changed server. Then the kind is the first in the table that fits.

The reasons inside the error types have words too: `UnsupportedReason`, `CheckReason`, `GrabReason` and `RedirectReason` each have a `String()`, such as `wrong_app` or `base_path`.

### What each error holds

When arrapi reports a failure answer's HTTP status, the error holds an [`*arrapi.StatusError`](https://pkg.go.dev/github.com/cplieger/arrapi/v4#StatusError), alone or inside another arrapi error; its doc comments say what it renders and matches. Its [`IsTransient`](https://pkg.go.dev/github.com/cplieger/arrapi/v4#StatusError.IsTransient) reports false for a 429, which a read still retries ([Retries](#retries)).

A by-ID read such as `SeriesByID` returns `(zero, false, nil)` for a 404 that carries the detected version. A 404 without the header can be a proxy's page, so it is a 404 `*StatusError` with `Attributed` false.

A version change is an [`*arrapi.ServerChangedError`](https://pkg.go.dev/github.com/cplieger/arrapi/v4#ServerChangedError) ([How arrapi uses `X-Application-Version`](#how-arrapi-uses-x-application-version)).

arrapi adds `arrapi.ErrCommandNotSent` and `arrapi.ErrCommandOutcomeUnknown` only to a command's attempt ([Commands](#commands)); an error your own transport returns can carry its own.

A data answer that does not decode returns an [`*arrapi.DecodeError`](https://pkg.go.dev/github.com/cplieger/arrapi/v4#DecodeError), whose doc comments describe what it holds. Its text names the byte and the place, as in `arrapi: decode /api/v3/history/since: wrong type at byte 46 in [0].data.guid: want string, got number`. `Series` and `Movies` read the answer one item at a time, so there the text begins with the item, `list item 3:`, and the bytes count from that item. Where the JSON itself is broken, no item is named and the bytes count from the start of the answer. A list item without an ID of 1 or more is such an error too, and its text names the place in the list, as in `arrapi: decode /api/v3/movie: list item 17 has no id of 1 or more`. The first item is 0. A call you make with an ID below 1 fails before arrapi sends anything. Detection wraps a status answer that does not decode in an `*arrapi.UnsupportedAPIError`, and an `/api` answer that does not decode sends it to the status paths ([Detection](#detection)).

Every error is safe to log:

- The API key is redacted from every field and every error text. The encoders that can write the key into an answer, Go's `net/url` and `encoding/json` and .NET's `Uri.EscapeDataString`, `WebUtility.UrlEncode` and System.Text.Json, leave a key of letters, digits, `.`, `_` and `-` as it is. So the key as sent is the only form those encoders write. A JSON writer may escape any character (RFC 8259 section 7), so an echo written another way is outside this guarantee. So is a hand-set key that is also a word of arrapi's or httpclient's own wording, of your base URL or of a request path, such as `arrapi`, `refused`, `proxy`, your host's name or an item's id: that word stays in an error's fixed text and in a record's `path`, the `Error()` of a `*arrapi.RedirectRefusedError` or an `*httpclient.ProxyConnectError` you reach with `errors.As` included. Such a key that is also a word of a failed dial's or lookup's text, such as `proxy`, `tcp` or `lookup`, costs the error the part of its tree that renders it: a proxy arrapi cannot reach loses its `*httpclient.ProxyConnectError`, and a failed lookup its `httpclient.CauseOf` class and transient verdict. `errors.Is` holds, and arrapi's own retries still follow the cause. A generated key, 32 hex digits, is no such word.
- C0 and C1 control characters, DEL, Unicode bidi controls and the U+2028 and U+2029 separators become spaces, and invalid UTF-8 becomes U+FFFD. CR and LF stay in `Body`, for a sink that escapes them, as slog's handlers do. `Message` and the `Error()` text of every error arrapi returns are one line: there CR and LF become spaces too. An error you reach inside it with `errors.As`, such as a TLS certificate error, renders its own text.
- A transport error carries no URL, so a redirect target's path and query never reach it. The text of a failed request, a refused redirect or a request arrapi could not build is at most 512 bytes, ending in `...` when cut; `errors.As` still reaches a `*arrapi.RedirectRefusedError` with its whole text. Only fixed words go in front of it: a command's `arrapi.ErrCommandNotSent` or `arrapi.ErrCommandOutcomeUnknown` text and httpclient's `attempt timeout:` mark.

## Values across an upgrade

A detection serves one server version, so the values you hold from calls made before and after an in-place upgrade can come from different APIs. Each value is correct for the server that answered. `Info.Features` describes the detection behind that `Info`, so read the per-item fields, such as `Series.Order.Official`, when you hold values across calls.

## Reads from one server version

`sonarr.Client.Pin` runs a fresh detection and returns a `sonarr.Pinned`, which has the client's eight reads. Every value a `Pinned` read returns comes from an answer that carries the pinned `X-Application-Version`, so a series list and the episodes you read for it are numbered in one order even when Sonarr is upgraded during your pass.

- `Pin` gives each detection request the same attempts and backoff as a read. Only your context bounds it, where `Info` sends one attempt per request.
- A `Pinned` read retries as a client read does. When its detection is stale, it re-detects or reuses a detection, and continues only when that detection names the pinned version.
- When Sonarr answers as another version, a minor upgrade included, a `Pinned` read returns an `*arrapi.ServerChangedError` and never switches APIs. It keeps doing so until an answer from the pinned version reaches the client again. Take a new `Pin` to read the new version.
- An error answer without `X-Application-Version` does not end the pin, and the next `Pinned` read goes on as before. Sonarr 4, and Sonarr 5 before 5.0.0.2701, send it on no error answer their exception handler writes, such as a list read for a series that no longer exists. Current Sonarr 5 sends it on its API error answers.
- `Pinned.Info` reports the pinned detection without a request. Its `Features` hold for every read of that `Pinned`.

Radarr has one API, so `radarr.Client` has no `Pin`.

A URL from `MediaCoverURL` keeps the API path of the detection it was built from. After an upgrade it names `/api/v3` until another call's answer ends that detection. `Info` and the commands detect fresh, so any of them ends it.

## Concurrency

A single `sonarr.Client` or `radarr.Client` is safe for concurrent use and starts no goroutines. Concurrent first calls share one detection, so calls that share a detection can get the same error value: treat a returned error as read-only. Reads are not merged, so each call makes its own request and returns a slice no other call shares. Cache at your own layer to avoid repeated fetches. Several clients are independent, each with its own detection. `Close` releases idle connections and is safe to call more than once.
