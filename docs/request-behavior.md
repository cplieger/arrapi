# Request behavior

This page sets out how arrapi detects the server's API, sends, retries, bounds and reports every request. Read it if you tune retries and timeouts, pass your own `*http.Client`, run Sonarr or Radarr behind a reverse proxy, or log arrapi's errors.

## Construction

- `baseURL` must be an absolute `http` or `https` URL with a host and no query or fragment. A path is allowed, for a reverse proxy that serves the app under a sub-path. A trailing slash is removed.
- `baseURL` must carry no user name or password. Sonarr and Radarr authenticate with the API key alone, so `sonarr.New`, `radarr.New`, `sonarr.Check` and `radarr.Check` refuse a base URL carrying user info; the error names the fault and the fix in words and renders no part of the URL, so a start-up log records no password. `Series.WebURL` and `Movie.WebURL` drop user info from the base URL you pass them.
- The API key must not be empty or only whitespace, and may hold only letters, digits, `.`, `_` and `-`. A key Sonarr or Radarr generates is 32 hex digits and always passes. A key you set by hand (`Sonarr__Auth__ApiKey`, `Radarr__Auth__ApiKey` or `ApiKey` in `config.xml`), which the server accepts as written, must use only these characters, or `New` refuses it. `sonarr.New` and `radarr.New` return an error instead of a client when a check fails. The error names the rule, never the URL or the key.
- `New` sends no request and starts no goroutine. The first call detects the API.
- The key is a `masked.Secret` (`github.com/cplieger/go/masked`), so a URL variable and a key variable cannot be swapped without a compile error. arrapi reveals it only to validate it, to set the `X-Api-Key` header and to match it for redaction. Every printer that reaches its methods renders `[redacted]`, or the empty string for the zero `Secret`, which `New` refuses as an empty key. `fmt` printing a struct's unexported field that holds one finds an address or masked bytes, never the key.
- `WithObserver` is the one arrapi signature that takes or returns an httpclient type: it takes an `httpclient.Observer` from `github.com/cplieger/go/httpclient/v2` ([Observing calls](#observing-calls)). arrapi reports status, size, decode and redirect failures in its own types. An httpclient error type reaches an error arrapi returns from two places only: a proxy failure, whose `*httpclient.ProxyConnectError` you read with `errors.As` ([Outbound proxy](#outbound-proxy)), and code of yours, since the error a `CheckRedirect` or a transport of yours returns can stay reachable inside arrapi's. A client you do not observe, with no proxy and no redirect policy or transport of yours, needs no httpclient import.

## Detection

arrapi reads three server shapes:

| Server | API arrapi reads |
| --- | --- |
| Sonarr 4 | `/api/v3` |
| Sonarr 5 and later | `/api/v5` |
| Radarr | `/api/v3` |

A Sonarr 5 reachable only through `/api/v3` is refused. Its `/api/v3` reports each series in the series' own episode order as if it were TheTVDB's aired order, so a Sonarr 4 reader would read wrong season and episode numbers there.

A detection sends `GET /api`, which names the API the server announces, then `GET /api/<api>/system/status`, which names the application and its version. When `/api` is hidden, a Sonarr client tries `/api/v5/system/status` and then `/api/v3/system/status`, and a Radarr client tries `/api/v3/system/status`. Each detection sends two or three requests, plus any retries its call's budget allows.

A detection fails with an `*arrapi.UnsupportedAPIError` when the server answers but cannot be read. Its `Reason` and its text name the fix:

| Reason | What happened | Fix |
| --- | --- | --- |
| `ReasonV5Unreachable` | `/api/v5/system/status` answers 404 while `/api` announces v5 or `/api/v3` answers as Sonarr 5 or later, or the status path of an announced later generation arrapi does not declare answers 404 | let `/api/v5` through the reverse proxy; for an undeclared generation, check what answers at its status path |
| `ReasonNoVersionHeader` | an answer lacks a single well-formed `X-Application-Version` | let the header through the reverse proxy |
| `ReasonNotAPI` | a status path answers 200 with no usable status: a web page, another API's JSON, JSON naming no application or version, or a body over the cap | fix the base path in the URL |
| `ReasonDamagedAnswer` | a status path answers 200 with a JSON media type and a body, read whole within the cap, that does not parse | look at the server and any proxy in front of it |
| `ReasonWrongApp` | the URL answers as another application | point the URL at the right application |
| `ReasonUnsupportedVersion` | a Sonarr below 4, one announcing or answering API v3 at a major other than 4, or one answering `/api/v5` at a major below 5 | run Sonarr 4 or 5 |
| `ReasonUnknownGeneration` | the server announces an API arrapi does not read | update arrapi |

With `ReasonNotAPI`, `Err` holds the status answer's `*arrapi.DecodeError`, or its `*arrapi.ResponseTooLargeError` when the body was over the cap, and `errors.As` reaches it. It is nil when the body decoded but named no application or version. With `ReasonDamagedAnswer`, `Err` holds the `*arrapi.DecodeError` of an answer whose media type is JSON (`application/json` or a `+json` type, any ASCII case) and whose JSON does not parse. arrapi decides this on the answer as sent, so the reason holds where that error's `ContentType` is redacted or cut short, or its `Err` is nil because its text would render your key.

The text names the fix in arrapi's own words. It renders a value the server sent only where that value is identical to an application name arrapi declares (`Sonarr`, `Radarr`): a server version, a generation token and an application name that is neither Sonarr nor Radarr render nowhere and stay readable as `Version`, `Current`, `Deprecated` and `App`. So `ReasonUnsupportedVersion` and `ReasonUnknownGeneration` name no version and no generation, and `ReasonWrongApp` says the URL does not answer as the application you asked for when the name it reported is not one arrapi reads. `ReasonV5Unreachable` takes its sentence from the status path that answered and says only what the probes saw: an announced v5 whose `/api/v5` status path answers 404, a `/api/v5` status path that answers 404 while `/api/v3` answers as Sonarr 5 or later, or an announced generation arrapi does not declare whose status path answers 404, which names no fix. The status path of an announced generation arrapi does not read appears as `/api/{current}/system/status` in every error, log record and observer report the detection makes, its `Path` fields included, while the request goes to the real path.

Any other answer to a detection request is returned as it came. A 401 is a 401 `*arrapi.StatusError`, and a URL where every detection request answers 404 gives a 404 `*arrapi.StatusError`.

`Info` runs a fresh detection every time, sends one attempt per request and takes at most 5 seconds, so it suits a connection test. `Pin` also detects fresh, under the read budget ([Reads from one server version](#reads-from-one-server-version)). Every other call uses the client's current detection, or detects first when it has none.

## Connection check

`sonarr.Check` and `radarr.Check` test a URL and key a setup form has not saved. Each validates them as `New` does, runs the detection `Info` runs (one attempt per request, at most 5 seconds) and returns the same `Info`. It sends nothing beyond the detection, keeps no client, and closes its connections unless you passed `WithHTTPClient`. `WithMaxAttempts`, `WithBaseDelay` and `WithTimeout` have no effect on it.

A failure is an `*arrapi.CheckError`. Its `Reason` says what to fix, and `errors.Is` and `errors.As` reach the failure it met. The first matching row wins:

| Outcome | `Reason` |
| --- | --- |
| `New` refuses the key | `CheckKey` |
| `ReasonWrongApp`: the status answer names another application | `CheckWrongApp` |
| `ReasonDamagedAnswer`: a status path answers 200 with JSON that is cut or malformed | `CheckServer` |
| `ReasonNotAPI`: a status path answers 200 with anything else that is not a status (a web page, another API's JSON, an over-cap body) | `CheckNotArrAPI` |
| any other `*arrapi.UnsupportedAPIError` | `CheckUnsupported` |
| an `*arrapi.ServerChangedError`: an answer from another server version during the check, whatever its status | `CheckServer` |
| an `*arrapi.StatusError` with code 401 or 403 | `CheckKey` |
| an `*arrapi.StatusError` with code 404: the last status path detection tries answers 404 | `CheckBasePath` |
| an `*arrapi.StatusError` with code 400, which a TLS port can send to a plain `http://` request | `CheckURL` |
| any other `*arrapi.StatusError` | `CheckServer` |
| a probe's answer arrived, status line and headers read, and its body could not be read: the connection closed mid-body, a proxy cut the answer, or the 5-second bound ended mid-body | `CheckServer` |
| `New` refuses the URL, or any failure no row above names: a dial, DNS, TLS or redirect failure, or the 5-second bound ending before the failing probe's answer arrived | `CheckURL` |

A 401 from a sign-in proxy also reads as `CheckKey`, since no header tells it from Sonarr's own. A forward-auth proxy that redirects to a sign-in page on another origin is refused before the key leaves the origin, so it reads as `CheckURL`, and the error names that origin. `CheckError.Error` renders the cause's text. When your context ends before the check finishes, `Check` returns `ctx.Err()`, not a `CheckError`. A non-nil `WithProxy` beside `WithHTTPClient` is a fault in your code, not the connection, so `Check` returns the same error `New` does, not a `CheckError`.

## Why every answer needs `X-Application-Version`

Sonarr and Radarr put an `X-Application-Version` header on the answers their API controllers write under `/api`. An error their exception handler writes, such as their own 500s, can come without it, and so can a proxy's error page. arrapi compares the header of every data and command answer with the version the client detected before it reads the body. Detection's probes are the one exception. They run before any version is known, so arrapi decodes a probe's successful answer without the header, then refuses a status answer that lacks it with `ReasonNoVersionHeader`: `system/status` must name the server, header included, before arrapi picks an engine.

- An answer from another version is never decoded, and it ends the client's detection. When its attempt and detection budgets allow, the read then goes on within the same call with a detection that names the new server, as [Retries](#retries) describes. Otherwise it returns an `*arrapi.ServerChangedError`, and a later call detects. After an in-place upgrade from Sonarr 4 to Sonarr 5, the next answer carries the 5.x header and the read can move to `/api/v5`.
- A successful answer without the header is refused with `ReasonNoVersionHeader`, because it cannot show that the server changed; for a command that error is wrapped in `arrapi.ErrCommandOutcomeUnknown`, since the server may have run it ([Commands](#commands)).
- An error answer without the header becomes an `*arrapi.StatusError`, and it ends the client's detection. A 408, a 429, or a 5xx other than 501, 505, 506, 508, 510 and 511 without the header is retried within the same call while the budgets allow, as [Retries](#retries) describes. Any other such error is returned at once, and a later call detects.

A detection stays in use until an answer shows another version or no header, or until a detection that reached the server fails. A failed `Info` that got an answer makes the next call detect again. A failed `Info` that reached nothing, such as a refused connection, changes nothing.

A different server that sends the identical version string cannot be told apart by any answer.

## Retries

One call sends at most `WithMaxAttempts` attempts (default 3) for its own request, wherever they go, and runs at most one detection.

- A 408, a 429, or a 5xx other than 501, 505, 506, 508, 510 and 511 that carries the header is retried on the same detection.
- A 408, a 429, or a 5xx other than 501, 505, 506, 508, 510 and 511 without the header, Sonarr's own 500s among them, is retried after one fresh detection when the call used a stored detection. So is a transport error on the hop of a redirect without the header. When the call already detected, both retry on that detection.
- Any other transient transport error, such as a refused connection, a reset, a per-attempt `WithTimeout` expiry or a proxy's 5xx refusal of the tunnel, is retried on the same detection.
- When an answer shows another server version, or another call's answer did so before this attempt left, a read moves to a detection installed since, or detects when the call has not detected yet. Otherwise it returns an `*arrapi.ServerChangedError`.
- Any other 4xx, a 501, 505, 506, 508, 510 or 511, and a transport error that is not transient, fail at once.
- The wait before a retry is the answer's `Retry-After`, or the wait a transport or body-read error asks for as an `httpclient.RetryAfterHint` that `httpclient.LogSafeError` keeps, capped at 60 seconds. Without one it starts at `WithBaseDelay` (default 1s), doubles after each retry and is drawn at random between half and all of the current delay. A read that moves because an answer named another server version waits nothing.

## Logging

arrapi writes these `slog` records, each labeled `arrapi`:

| Message | Level | When |
| --- | --- | --- |
| `arrapi failed, retrying` | Debug | before each retry, with `attempt`, `max`, `delay`, `fresh`, `app`, `path`, `status` and `error` |
| `arrapi succeeded after retry` | Debug | when a retried call succeeds, with `attempts` |
| `arrapi retries exhausted` | Warn, or Debug under `WithMaxAttempts(1)` | when the budget ends a call, with `attempts`, `bound`, `app`, `path`, `status` and `error` |
| `arrapi: command accepted; its answer was not read` | Warn | when a search command's answer could not be read, with `app`, `path` and `error` ([Commands](#commands)) |
| `arrapi: detected` | Debug | after each detection, with `app`, `version`, `api` and `deprecated` |
| `arrapi: server version changed` | Info | when an answer names another version, with `app`, `from` and `to` |

Without `WithLogger`, the records go to `slog.Default()`. arrapi writes no other log lines and returns every failure as an error. No record carries the URL or the key. `path` is the request path without its query, and `status` is the HTTP status of an error answer, absent when the failure had none. `version` is the answer's `X-Application-Version`, and `from` and `to` are the old and the new version: each is digits and dots, with the key redacted as in error text.

By default no record carries free text the server sent: beyond the version header above, every attribute is arrapi's own. The `error` attribute is a fixed class, the first that the error matches:

| Class | Error |
| --- | --- |
| `server_changed` | `*arrapi.ServerChangedError` |
| `status` | `*arrapi.StatusError` |
| `too_large` | `*arrapi.ResponseTooLargeError` |
| `decode` | `*arrapi.DecodeError` |
| `no_id` | a command answer with no id of 1 or more |
| `transport` | any other error, such as a refused connection or a timeout |

`WithLoggedErrorText(true)` makes `error` the text of `httpclient.LogSafeError` of the error instead. That text can hold bytes the server sent through a transport cause, a failure reading a response body for instance, made safe to log as described under [Errors](#errors). A `*arrapi.StatusError` renders the path and the status alone, so neither the server's message nor the body of an error answer reaches a record this way. The errors arrapi returns are the same with or without it.

## Observing calls

`WithObserver(o)` takes an `httpclient.Observer` and reports every call arrapi makes to it: one `httpclient.Attempt` per attempt, in order, then one `httpclient.Outcome` for the call. One call is one read, one command, one interactive release search or one detection probe, so a detection reports a call per arm it walks, and a health screen counting outbound calls counts them. A call that never begins an attempt reports nothing, not an `Outcome` with no attempt: a read whose detection fails reports that detection's probes and no call of its own, and so does a call an argument check ends before any request, a `Check` that refuses the URL or the key included.

arrapi runs its own retry loop above your `*http.Client`, because which outcomes are worth another attempt is Sonarr and Radarr knowledge: see [Retries](#retries). So an observer installed on a transport of your own, through `httpclient.TransportConfig.Observer`, sees each HTTP try as a call of its own with no retry: a 503 arrapi retried twice reads there as three failed calls. `WithObserver` is the seam that pairs them.

- `Attempt.Number` counts within the arrapi call: 1 for its first attempt, 2 for the retry after it. A call that moves to another detection goes on counting.
- `Outcome.Attempts` is how many attempts the call began, whether or not an `Attempt` func is set. A command and an interactive search are sent once, so each reports one attempt and `Attempts` of 1. An attempt arrapi refused before it left the client is reported as an attempt too and spends none of the retry budget, so a read's `Attempts` can be higher than `WithMaxAttempts`: a read whose server answered another call with a new version between the read drawing its detection and its request leaving is refused that way, then moves to another detection and sends. The ceiling under [Retries](#retries) bounds the attempts a call sends, not the attempts it counts.
- `Attempt.Wait` is the sleep arrapi starts before its next attempt. It is zero when the call ends on that attempt, whether or not a sleep had already run, and zero as well when arrapi sends the next attempt with no sleep at all, which is what a read moving to another detection on evidence from outside the client does. So a zero `Wait` does not mark a call's end: the `Outcome` is what delimits a call. An attempt whose wait your context cuts short keeps it, and the `Outcome` carries the context's error.
- `Attempt.Status` is the status of the failure answer the attempt ended on, and `Attempt.RetryAfter` the wait that answer or the attempt's error, as `httpclient.LogSafeError` leaves it, asked for, capped at 60 seconds. `Status` is zero for an attempt that got no failure answer: one that succeeded, one whose accepted answer's body failed to read, decode or fit its cap, and one that got no answer, and `RetryAfter` is zero when nothing asked for a wait, as they are for `httpclient.Do`; an error from your own transport can ask for one with no answer at all. An attributed 404 to a by-id read is a success: the item is gone, not the call. So is a probe arrapi refused after reading the answer: a wrong `appName`, a missing `X-Application-Version`, a status body naming no application or version, and a generation arrapi does not read are all judged on an answer the probe accepted, so each reports a call with no error and no status while `Info`, `Check` or the read that detected returns an `*arrapi.UnsupportedAPIError`. So a health screen needs the methods' errors as well as `Outcome.Err`.
- `Attempt.Err` and `Outcome.Err` have passed through `httpclient.LogSafeError`, which drops the `*url.Error` that would print the request URL; the key is redacted from them as from every error ([Errors](#errors)). Each is the error the reported call ended on, which the method you called can return as it came, wrap, or replace with one that does not reach it: with `ReasonV5Unreachable`, the `/api/v5` status probe reports its own 404 `*arrapi.StatusError`, and the `*arrapi.UnsupportedAPIError` the method returns carries no `Err`, so `errors.As` does not reach that 404 from it. `ReasonDamagedAnswer` does hold the answer's error, as `ReasonNotAPI` does when it has one, and `Check`'s `*arrapi.CheckError` wraps the failure it met.
- `Attempt.Cause` is `httpclient.CauseOf` of the attempt's transport, body-read or redirect-refusal error as `httpclient.LogSafeError` leaves it, read before the key is redacted ([Errors](#errors)). A transport or body-read error carries arrapi's per-attempt timeout mark when the attempt's bound had ended by the time it failed while your context had not; a refused redirect never does.
- A command's record carries its verdict in the error rather than in a field of its own: `errors.Is(Attempt.Err, arrapi.ErrCommandNotSent)` and the same question on `Outcome.Err` answer as the method's error does, as does `arrapi.ErrCommandOutcomeUnknown` ([Commands](#commands)). No record field holds the verdict.

The funcs run on the goroutine that made the call, outside any lock, so they must return quickly and must not call back into the client. An attempt is reported once arrapi knows whether another follows it, so the record of an attempt arrapi retried arrives after that attempt's wait rather than as it ended, and the `Outcome` arrives as the call returns. Concurrent calls report concurrently, and a read that detects mid-call reports that detection's probes as calls of their own, interleaved with its own records, so a func that keeps state must synchronize. A nil func is skipped and the zero `Observer` reports nothing.

Setting it does not touch an observer you installed on your own transport: dropping that one is yours to do, and arrapi disabling a seam you installed would be worse than counting twice.

## Timeouts

- A deadline on your context is the total budget across every attempt and wait, used as-is.
- When your context has no deadline, `WithTimeout` (default 120s) bounds each attempt, including the decode of its body. The attempt count then bounds the total.
- A zero or negative `WithTimeout` or `WithBaseDelay` falls back to its default.
- `Info` sets its own 5-second bound. A shorter deadline on your context wins.

## Commands

The commands are `RescanSeries`, `SeriesSearch`, `SeasonSearch` and `EpisodeSearch` on `sonarr.Client`, `RescanMovie` and `MoviesSearch` on `radarr.Client`, and `Grab` on both. Each runs a fresh detection, then sends its command once. They never retry and never follow a redirect, because Go turns a `POST` answered with a 301, 302 or 303 into a `GET`, whose 2xx would read as the command's success.

- Any 2xx that carries the detected version is success.
- A 2xx from another version, or without the header, returns an error that satisfies `errors.Is(err, arrapi.ErrCommandOutcomeUnknown)`. The server may have run the command, and arrapi does not send it again.
- A failed command carries at most one of two verdicts on whether the server may have run it, and never both. `errors.Is(err, arrapi.ErrCommandNotSent)` is true only when the request provably never left the client: nothing was handed to the transport, which is the refusal below and a context already cancelled, or arrapi's transport asked for a connection and never got one, such as a refused dial, a DNS failure or a TLS handshake that failed. Everything else that may have reached the server satisfies `errors.Is(err, arrapi.ErrCommandOutcomeUnknown)` instead: a reply lost after the request went out, a write cut short, a header-less 502 or 504, which an intermediary writes about an exchange it may have forwarded, and any attempt through an `http.Client` of yours whose `RoundTripper` reports no connection, since arrapi cannot then tell a refused dial from a lost reply. A non-success answer to the command's own request carries neither sentinel, apart from the header-less 502 or 504 above: whether the server attributed it to itself, another version answered it, or it arrived without the header, the command reached a server that answered and refused, so the outcome is in the status its `*arrapi.StatusError` or `*arrapi.ServerChangedError` carries.
- A redirect answer is an `*arrapi.StatusError` with its 3xx code. Sonarr answers 307 to a URL that lacks its base path, so a command through such a URL fails while reads follow the redirect.
- When the detection the command was sent on is no longer the client's current one as the command leaves, which another call's answer can cause, arrapi refuses the command before handing it to the transport, so the call returns an `*arrapi.ServerChangedError` wrapped in `arrapi.ErrCommandNotSent`: the not-sent case the verdict bullet above states.
- An argument a search refuses, such as a series id below 1 or an empty id list, returns an error before any request, the detection included.

A search command returns the id of the command that runs it, read from the server's answer. When an equal command is already queued or running, the server answers with that command, so you get its id. The id is best-effort: once the server has accepted the command, an answer arrapi cannot read, one over 1 MiB, or one with no id of 1 or more returns id 0 with a nil error. arrapi then logs one `Warn` record, `arrapi: command accepted; its answer was not read`, with the app, the path and the cause, as [Logging](#logging) describes. An error there could make you send a search, and the grab it can make, twice.

A 2xx says the server queued the command, not that the item exists. Sonarr accepts a series id it does not hold and fails that command when it runs; Radarr skips a movie id it does not hold. Sonarr records a grab a search makes with the release source `arrapi.SourceUserInvokedSearch`.

`Grab(ctx, guid, indexerID)` asks the server to grab one release from an interactive search it ran in the last 30 minutes, through its own download client and history. A refusal the server explains in its own words is an `*arrapi.GrabError` whose `Reason` says why:

- `arrapi.GrabNotCached`: a 404, the release left the server's 30-minute search cache. Search again.
- `arrapi.GrabUnmapped`: a 404, the server could not map the release onto a series and its episodes, or onto a movie.
- `arrapi.GrabUnavailable`: a 409, the server could not get the release from the indexer.

A `*GrabError` wraps the refusal's `*arrapi.StatusError`, so `errors.As` reaches its code and message. The sentence is read from the answer as the server sent it, before the key is redacted and whatever the 512-byte cap on `Message`, when its body is at most 64 KiB. Sonarr 5 follows the 409 sentence with its download error, which can quote the release's magnet link, so arrapi replaces the `Message` and `Body` of every failure answer to a grab from the first magnet link to the end with `[***]`, also when `Body` writes the scheme with JSON escapes: the link's tracker URL can carry a passkey, and the refused link can hold a space, a quote or a line break, so no character reliably marks where it ends. Any other refusal, such as a proxy's 404 or a 409 the server gives for another cause, is a plain `*arrapi.StatusError`. Sonarr 4 and Radarr send these refusals without the version header, so `Attributed` is false on them, and the server's sentence is what classifies them. A refusal from another server version is an `*arrapi.ServerChangedError`, never a `*GrabError`.

## Release searches

`SeasonReleases` and `EpisodeReleases` on `sonarr.Client`, and `MovieReleases` on `radarr.Client`, run the server's interactive search, which queries every indexer the server has enabled. Each runs a fresh detection, then sends the search once. No answer is retried, and an answer from another server version is an `*arrapi.ServerChangedError`, not a search sent again there. Call again to search again.

- A search can take minutes. Each attempt ends at your context's deadline, else at `WithTimeout` (default 120s), so pass a deadline when the server's indexers are slow.
- The answer is read up to the list cap ([Size limits](#size-limits)).
- The server keeps each result for 30 minutes, the window in which `Grab` can name it by its `GUID` and `IndexerID`.
- An argument a search refuses, such as a movie id below 1, returns an error before any request.

## Your own HTTP client

`WithHTTPClient(c)` sends every request, detection included, through copies of `c` whose `Transport` wraps the one in `c`, so arrapi sees every answer and every redirect. Your client keeps its connection pool, `Jar` and `Timeout`.

- Reads keep the [redirect rules](#redirects) of the default client whatever `c.CheckRedirect` allows, so the key never follows a redirect to another origin. `c.CheckRedirect`, when set, runs after them and can refuse more. Commands follow none.
- `c.Transport` must not follow redirects itself, as the `http.RoundTripper` contract requires. A transport that does hides a redirect from arrapi and can turn a command into a `GET` that reads as success.
- arrapi's `WithTimeout` still bounds each attempt when your context has no deadline.

`WithHTTPClient` is also how you share a connection pool, pin a CA with `httpclient.CATransport`, or inject a test client.

## Outbound proxy

arrapi reads no proxy from the environment: without `WithProxy`, the default client dials Sonarr or Radarr directly, even when `HTTP_PROXY` or `HTTPS_PROXY` is set. `WithProxy(fn)` sends the default client's requests, detection and `Check` included, through the proxy `fn` returns for each request, as `http.Transport.Proxy` does. A `nil` URL from `fn` dials that request directly, and a `nil` `fn` is the same as leaving the option out. `New` and `Check` refuse a non-nil `WithProxy` beside `WithHTTPClient`, because your client's transport would send around the proxy. The error names both options. Set the proxy on your own transport instead. `WithProxy(nil)` beside `WithHTTPClient` is accepted.

An app that takes its proxy from `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` reads them once at start and passes the result:

```go
proxy, err := envx.Proxy(httpclient.ProxyFunc) // github.com/cplieger/go/envx/v3
if err != nil {
	return err // a malformed value; the error names the variable, not its value
}
c, err := sonarr.New(baseURL, key, sonarr.WithProxy(proxy))
```

The redirect rules, the key redaction and the size limits hold the same through a proxy. A proxy sees the `X-Api-Key` header of every request to an `http` base URL. To an `https` base URL it sees only the host and port of the tunnel arrapi opens through it.

When the proxy refuses that tunnel, the error holds httpclient's `*ProxyConnectError`, from `github.com/cplieger/go/httpclient/v2`. `httpclient.ProxyConnectErrorOf(err)` returns it, and its `ProxyConnectReason()` is `httpclient.ProxyAuthRequired` for a 407, `httpclient.ProxyUnavailable` for a 5xx and `httpclient.ProxyRefused` for any other answer. Its text names neither the proxy, its login nor its answer. A 5xx refusal is retried as [Retries](#retries) describes, and the others fail at once. A SOCKS5 proxy's refusal gives the same error: `ProxyAuthRequired` for a refused login or no login method the proxy accepts, `ProxyUnavailable` for a failure on the proxy's side (replies 01 and 03 to 06), which is retried, and `ProxyRefused` for any other reply. A proxy arrapi cannot reach, or a proxy that closes the connection before the tunnel is up (an `https` proxy's TLS close_notify aside), gives the same error with `ProxyDialFailed`, `ProxyLookupFailed` or `ProxyTLSFailed`, retried as a direct connection's failure would be; a hand-set key that is a word of that failure's text gives the dial failure without the `*ProxyConnectError`, as [Errors](#errors) says, though arrapi still retries it and reports its cause as it would with the type. To an `http` base URL the proxy forwards each request, so its 407 or 503 is an ordinary `*arrapi.StatusError`.

## Redirects

Every request carries the `X-Api-Key` header and a `User-Agent` that names arrapi. Go forwards `X-Api-Key` across a redirect, because `net/http` withholds only the headers it treats as sensitive, such as `Authorization` and `Cookie`. So every read, through the default client or your own, follows a redirect only to the same origin, the same scheme, host and port:

- A redirect to another host or another port is refused, so the key never reaches another origin. The error reads `arrapi: <path> redirect to <origin> refused`.
- A redirect from `http` to `https` on the same host is refused too. The error names the URL to configure, base path included, for example `change the url to https://sonarr.example:8989/sonarr`.
- A redirect from `https` to `http` is refused, so a redirect never moves the key off an encrypted connection. An `http` base URL sends it unencrypted from the first request.
- At most 5 redirects are followed. The 6th fails with `arrapi: <path> stopped after 5 redirects`.

Every refusal by these rules is an `*arrapi.RedirectRefusedError` you can match with `errors.As`. Its `Reason` is `arrapi.RedirectOtherOrigin`, `arrapi.RedirectHTTPSUpgrade` or `arrapi.RedirectTooMany`. A scheme is part of an origin, so the refused downgrade from `https` to `http` reads as `arrapi.RedirectOtherOrigin`.

`Path` is the request path arrapi built, `Origin` the refused target's origin, `URL` the URL to configure on an upgrade and `""` otherwise, and `Followed` how many redirects were followed before the refused one. The error names no part of the target's path or query and wraps nothing. A hop your `CheckRedirect` refuses ends the call with arrapi's request error, through which `errors.Is` and `errors.As` can reach yours; the key redaction under [Errors](#errors), and the removal of a `*url.Error` your error wraps, can hide it. A `CheckRedirect` that returns `http.ErrUseLastResponse` makes the redirect the answer, read as an error answer.

A read follows a redirect a reverse proxy writes without `X-Application-Version` when the rules above allow it, and judges the answer at its target. A redirect a call ends on without the header, refused or not, ends the client's detection, as an error answer without the header does. A refused redirect is returned at once.

## Size limits

Each response body is read up to a cap before it is decoded:

| Response | Cap |
| --- | --- |
| A list, such as series, movies, episodes, `HistorySince`, `HistoryForSeries` or `HistoryForMovie` | 64 MiB |
| A single object, such as a series by ID, or a detection answer | 1 MiB |
| A cover file from `MediaCover` | the `limit` you pass |
| The body kept on a `*StatusError` | 64 KiB |
| A body arrapi discards, read only to reuse the connection | 2 KiB |

`Queue` reads `/queue/details`, which answers the whole queue as one list under the list cap. The paged `/queue` is not used, because the server re-sorts the queue between pages as downloads progress, so a paged read can miss an item.

An accepted body over its cap returns an `*arrapi.ResponseTooLargeError` with the request path and the limit, and is never truncated and decoded. The exceptions are a search command's answer, which gives id 0 ([Commands](#commands)), and an error answer, whose body a `*StatusError` keeps cut.

`MediaCover` accepts a file only when its `Content-Type` is the media type its extension names, parameters and ASCII case aside; a type holding any other byte, such as a dotted capital I, is refused. Sonarr and Radarr pick that type from the extension, so any other type, such as a proxy's HTML page, returns an `*arrapi.DecodeError` naming the type arrapi expected. An empty file is a `*arrapi.DecodeError` too. When a resized file such as `poster-250.jpg` is missing or empty, the server answers with the full-size `poster.jpg`, which can be larger than the limit you chose for the resized one.

## Errors

A GET succeeds only on 200, and a command on any 2xx, each carrying the detected version. Any other status returns an error holding an `*arrapi.StatusError`:

- `Code` is the HTTP status. A 204 or 206 to a GET is a `*StatusError` too, never decoded.
- `Path` is the request path, `/api/{current}/system/status` for the status path of an announced generation arrapi does not read.
- `Message` is the server's one-line message, at most 512 bytes, or `""` when it sent none or when `Body` had to be cut, since the message is read only from a whole body.
- `Body` is the response body, made safe to log as described below, at most 64 KiB. A body that was cut ends in `...`.
- `Attributed` is true when the answer to a read or a command carried the `X-Application-Version` of the detection the request was sent on, the sign that the server wrote it, not a proxy in front of it, though a proxy can copy the header. It is false for a detection probe's answer, for the status inside a `*ServerChangedError`, and for an answer without the header. False means unknown, not "a proxy": Sonarr 4, Sonarr 5 before 5.0.0.2701 and Radarr send their exception-built errors without the header. `Error()` does not render it.

`Error()` renders `arrapi: <path>: HTTP <code>` and nothing else, so no byte the server wrote reaches a log through it; `Message` and `Body` are the fields that carry the server's words for a caller that chooses to show them. `IsTransient()` reports true for a 408 or a 5xx other than 501, 505, 506, 508, 510 and 511, the statuses httpclient's `Do` retries by default. It reports false for a 429, which httpclient retries only through its rate-limit option; a read still retries a 429 itself, as [Retries](#retries) describes. `*StatusError` implements httpclient's `Transient` and `RetryAfterHint` interfaces, and matches httpclient's status-class sentinels as httpclient's own `*StatusError` does: `errors.Is(err, httpclient.ErrUnauthorized)` for a 401, `ErrForbidden` for a 403, `ErrRateLimited` for a 429 and `ErrServerError` for any status of 500 or above, through a `*GrabError` or `*ServerChangedError` that wraps it too.

A by-ID read such as `SeriesByID` returns `(zero, false, nil)` for a 404 that carries the detected version. A 404 without the header can be a proxy's page, so it is a 404 `*StatusError` with `Attributed` false.

An `*arrapi.ServerChangedError` says an answer came from another server version than the one the call relied on, or that version can no longer be confirmed. Its text names the origin and the versions, never a path. `To` is set only when the answering version differs from the one the call relied on, so its text says the server changed even when the key redacts both versions alike. A later call uses a current detection or detects again. It wraps the answer's `*StatusError` when the answer was not a success.

Two sentinels answer, for a command only, whether the server may have run it: `arrapi.ErrCommandNotSent` when the request provably never left the client, and `arrapi.ErrCommandOutcomeUnknown` when it may have reached the server and was not sent again. Each wraps the cause, so `errors.Is` reads the verdict and `errors.As` still reaches the error underneath. One command's error never wraps both, and no read, interactive search or detection probe wraps either: a GET's repeat is safe. [Commands](#commands) lists which failure gets which.

A body that does not decode returns an `*arrapi.DecodeError` naming the path, the field and the Go type. Its text holds no value the server sent. The decoder's error it wraps holds none either, except a `*json.SyntaxError`, whose text quotes the one invalid character or escape sequence, at most 12 bytes, escaped. Match it with `errors.As`:

- `Method` is `GET`, and `Path` is the request path without its query.
- `Status` is the answer's HTTP status. It is always exactly 200, because only a 200 answer to a GET is decoded.
- `ContentType` is the answer's `Content-Type` media type for display: parameters dropped, case kept, the API key redacted, one line, at most 64 bytes, or `""` when the answer had none. Tell a status answer's kind by its `UnsupportedReason`, not by this field.
- `Unwrap` returns the decoder's error: the `*json.SyntaxError` with its text and an `Offset` of 0, a `*json.UnmarshalTypeError` holding only the JSON kind, the declared field path and a Go type the call's result declares, with an `Offset` of 0, or nil for a date that is not RFC 3339, any other shape mismatch, and a `null` answer or item. It is also nil whenever its text would render the API key.

An error answer, a body over its cap and a body the network cut are never a `*DecodeError`, and arrapi never returns one for a command's answer.

Every error is safe to log:

- The API key is redacted from every field and every error text. The encoders that can write the key into an answer, Go's `net/url` and `encoding/json` and .NET's `Uri.EscapeDataString`, `WebUtility.UrlEncode` and System.Text.Json, leave a key of letters, digits, `.`, `_` and `-` as it is. So the key as sent is the only form those encoders write. A JSON writer may escape any character (RFC 8259 section 7), so an echo written another way is outside this guarantee. So is a hand-set key that is also a word of arrapi's or httpclient's own wording or of your base URL, such as `arrapi`, `refused`, `proxy` or your host's name: that word stays in an error's fixed text, the `Error()` of a `*arrapi.RedirectRefusedError` or an `*httpclient.ProxyConnectError` you reach with `errors.As` included. Such a key that is also a word of a failed dial's text, such as `proxy` or `tcp`, costs a proxy arrapi cannot reach its `*httpclient.ProxyConnectError`: `errors.Is` and the retry verdict hold. A generated key, 32 hex digits, is no such word.
- C0 and C1 control characters, DEL, Unicode bidi controls and the U+2028 and U+2029 separators become spaces, and invalid UTF-8 becomes U+FFFD. CR and LF stay in `Body`, for a sink that escapes them, as slog's handlers do. `Message` and the `Error()` text of every error arrapi returns are one line: there CR and LF become spaces too. An error you reach inside it with `errors.As`, such as a TLS certificate error, renders its own text.
- A transport error carries no URL, so a redirect target's path and query never reach it. The text of a failed request, a refused redirect or a request arrapi could not build is at most 512 bytes, ending in `...` when cut; `errors.As` still reaches a `*arrapi.RedirectRefusedError` with its whole text. Only fixed words go in front of it: a command's `arrapi.ErrCommandNotSent` or `arrapi.ErrCommandOutcomeUnknown` text and httpclient's `attempt timeout:` mark.

## Values across an upgrade

A detection serves one server version, so the values you hold from calls made before and after an in-place upgrade can come from different APIs. Each value is correct for the server that answered. `Info.Features` describes the detection behind that `Info`, so read the per-item fields, such as `Series.Order.Official`, when you hold values across calls.

## Reads from one server version

`sonarr.Client.Pin` runs a fresh detection and returns a `sonarr.Pinned`, which has the client's eight reads. Every value a `Pinned` read returns comes from an answer that carries the pinned `X-Application-Version`, so a series list and the episodes you read for it are numbered in one order even when Sonarr is upgraded during your pass.

- `Pin` gives each detection request the same attempts and backoff as a read. Only your context bounds it, where `Info` sends one attempt per request.
- A `Pinned` read retries as a client read does. When its detection is stale, it re-detects or reuses a detection, and continues only when that detection names the pinned version.
- When Sonarr answers as another version, a minor upgrade included, a `Pinned` read returns an `*arrapi.ServerChangedError` and never switches APIs. It keeps doing so until an answer from the pinned version reaches the client again. Take a new `Pin` to read the new version.
- An answer without `X-Application-Version` makes the next `Pinned` reads re-detect. Sonarr 4, and Sonarr 5 before 5.0.0.2701, send it on no error answer their exception handler writes, such as a list read for a series that no longer exists. Current Sonarr 5 sends it on its API error answers.
- `Pinned.Info` reports the pinned detection without a request. Its `Features` hold for every read of that `Pinned`.

Radarr has one API, so `radarr.Client` has no `Pin`.

A URL from `MediaCoverURL` keeps the API path of the detection it was built from. After an upgrade it names `/api/v3` until another call's answer ends that detection. `Info` and the commands detect fresh, so any of them ends it.

## Concurrency

A single `sonarr.Client` or `radarr.Client` is safe for concurrent use and starts no goroutines. Concurrent first calls share one detection. Reads are not merged, so each call makes its own request and returns a slice no other call shares. Cache at your own layer to avoid repeated fetches. Several clients are independent, each with its own detection. `Close` releases idle connections and is safe to call more than once.
