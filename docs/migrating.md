# Upgrading

This page lists, newest first, what a change asks of a caller. A version that asks nothing has no section here. To see the steps between two versions, run `git diff <old tag>..<new tag> -- docs/migrating.md` in a clone of this repository. Pin one exact dev tag of `go.escarcelle.dev/arrapi`.

## The module has a new name

arrapi has moved to the organisation escarcelle, and its module is `go.escarcelle.dev/arrapi` now. Its versions begin again at v1.0.0, so no `/v4` stands behind the name. The packages are `go.escarcelle.dev/arrapi/sonarr`, `go.escarcelle.dev/arrapi/radarr` and `go.escarcelle.dev/arrapi/arrtest`.

- **Replace `github.com/cplieger/arrapi/v4` with `go.escarcelle.dev/arrapi`** in every import, run `go get go.escarcelle.dev/arrapi@latest` and then `go mod tidy`. From the newest version under the old name, nothing else in your code changes. From an older one, follow the sections below as well.
- **Change all imports of one program at once.** To Go the two names are two modules, so a value of one has another type than a value of the other.

## A call ends with its own failure when the next attempt would come after your deadline

- **If your code expects `context.DeadlineExceeded` from a call with a short deadline**, expect the last failure as well. When the wait before the next attempt would outlast the deadline, the refused connection, the 429 or the 503 comes back at once, and `errors.Is(err, context.DeadlineExceeded)` is false. A call that got no answer in time still ends with the deadline.
- **If your code calls again in a loop of its own on such a failure**, give the loop a wait: the error's `RetryAfterHint` where it is above 0, else a backoff. Until now the rest of the deadline slowed it down.
- **If an alert watches `arrapi.request.exhausted`**, it can fire for these calls too, with `bound` as `deadline`.

## Each log line has a fixed name

- **If an alert, a dashboard or a search of your log looks for one of these texts**, look for the name instead. The level and the fields stay.

| Before | Now |
| --- | --- |
| `arrapi: command accepted; its answer was not read` | `arrapi.command.id_unknown` |
| `arrapi succeeded after retry` | `arrapi.request.recovered` |
| `arrapi failed, retrying` | `arrapi.request.retrying` |
| `arrapi retries exhausted` | `arrapi.request.exhausted` |
| `arrapi: server version changed` | `arrapi.server.changed` |
| `arrapi: detected` | `arrapi.server.detected` |

`arrapi.command.id_unknown` has one field more, `detail`, a sentence for a person.

## A failed call is told in one plain sentence

- **If a test, an alert or a search of your log reads the words of a failed call**, change it to the new ones, or better to `arrapi.KindOf`. The text begins as before, such as `arrapi: request /api/v3/series:`, and ends in the sentence of `httpclient.Describe`, such as `Nothing answers at the server's address and port.` or `The server's certificate has expired, or is not valid yet.`
- **If you put the error behind words of your own**, end them with a full stop: "Sonarr did not answer. " and then `httpclient.Describe(err)`. It knows a call without an answer, a status such as 401, a redirect that was refused, and an answer that is too large or cannot be read. For any other error show the text of the error itself.
- **For a search of your log, write the short word beside the sentence** as a field of its own: `cause` with `httpclient.CauseWord(err)`, such as `cause=refused`. With slogx, `slogx.Options{Cause: httpclient.CauseWord}` does it for every line whose `error` field is the error itself.

With httpclient v2.0.0-dev.49, a connection that does not come about within 30 seconds, as to a machine that is off, is a failed try, and a read is tried again. Give a call its own deadline where that is too long. An address with a double slash in its path, a zero in front of its port or a name with letters outside ASCII is taken again.

## The small libraries of cplieger/go are one module, core

`New` takes the `masked.Secret` of `github.com/cplieger/go/core/masked` now. A `*jsonx.Error` under an `*arrapi.DecodeError` is the one of `github.com/cplieger/go/core/jsonx`.

1. Take the newest version of every other library of `cplieger/go` you use in the same step, httpclient for example, so that all of them stand on core.
2. Change the import `github.com/cplieger/go/masked` to `github.com/cplieger/go/core/masked`. [Its page on upgrading](https://github.com/cplieger/go/blob/dev/core/docs/migrating.md) has a command that does it for all of them.
3. If you look for a `*jsonx.Error`, change `github.com/cplieger/go/jsonx/v2` to `github.com/cplieger/go/core/jsonx`.

## A proxy function sees where a request goes and nothing else

- **If the function you pass to `WithProxy` reads the path, the query or a header**, put what it needs, but no key, into the context of the call. It gets the method, the context, the scheme and the host. `httpclient.ProxyFunc`, `http.ProxyURL` and `http.ProxyFromEnvironment` need no change.

## The release name parser is a library of its own

`arrapi/v4/releasename` and `arrapi/v4/releasename/upstream` moved to [releasename](https://github.com/cplieger/releasename), with the same functions and patterns. The names in Sonarr's and Radarr's own tests read the same with both.

- **If you read release names**, run `go get github.com/cplieger/releasename@v1.0.0-dev.1` and change the imports. `github.com/cplieger/arrapi/v4/releasename` is now `github.com/cplieger/releasename`, and `github.com/cplieger/arrapi/v4/releasename/upstream` is now `github.com/cplieger/releasename/upstream`. `Cut` and `Codec` are `uint32` now, so widen a field or a column that stores one. If another module you use takes these types, update both together.
- **If you import `releasename/upstream/episode`**, it is gone and has no successor. Stay on v4.0.0-dev.94 of arrapi, or copy the `.go` files of that folder without its tests, together with the `LICENSE` and `THIRD_PARTY_NOTICES.md` of `releasename/upstream`.

All code in arrapi is under Apache-2.0 now. The code under the GPL left with the parser, and so did the dependency `regexp2`.

## `Info` and `Check` keep to your deadline

- **If you call `Info` or `Check` with a context that has a deadline**, that deadline counts, also a longer one. They never ran longer than 5 seconds before. Without a deadline it stays at 5 seconds.
- **If you handle a `Check` that ran out of time**, look for the `*arrapi.CheckError`. A passed deadline is one now, with `CheckURL` when no answer came. Only a canceled context gives its own error.

New beside it: `RetryAfter` of a `*arrapi.StatusError` holds how long the server asks to wait. A test can set it.

## A command counts as not sent only when that is proven

- **If you pass a client whose `Transport` is a type of your own**, one for logs or traces for example, put `httpclient.WitnessSend` around the `*http.Transport` inside it. Without it, a command that found no connection now says `arrapi.ErrCommandOutcomeUnknown`, because nothing shows what your type did with the request.

## An answer that does not decode names the exact place

arrapi decodes with `jsonx` from `github.com/cplieger/go/jsonx/v2` now.

- **If you look for a `*json.SyntaxError` or a `*json.UnmarshalTypeError` under an `*arrapi.DecodeError`**, look for the `*jsonx.Error` instead. Its `Kind` says what is wrong, such as `jsonx.Malformed` or `jsonx.WrongType`. Its `Offset` and `Path(nil)` say where. The answer `null`, a `null` item of the list itself, an item without an ID, an empty file and a file of another type have a sentence of arrapi's own and no `*jsonx.Error`. A `null` deeper inside is `jsonx.NullItem`.
- **If a test compares the text of a decode error**, change the text. `field tags: item 1 is null` is now `null item at byte 18 in [0].tags[1]`.
- **If your tests answer with JSON of their own**, write every name as Sonarr and Radarr write it, `tvdbId` and not `TvdbId`. A name in another case is no longer read. A name that comes twice in one object, and text that is not valid UTF-8, are errors.

## The address is read as in the other libraries

`New` and `Check` read the server's address with httpclient's `ParseBaseURL`. The error for a wrong one holds an `*httpclient.BaseURLError`, whose `Reason` is one word for your settings page.

- **If the path of the address holds `..`, a double slash or `%2F`**, or the name of the server has letters outside ASCII, write it plainly, a name as `xn--...`. Write a space in the path as `%20`, an `@` as `%40` and a letter outside ASCII as its percent escape. A port has no zeros in front, and a `:` is followed by one. Such an address was sent as it was written.
- **If a test compares the text of the error for a wrong address**, compare the `Reason` instead. The sentence is httpclient's now.

## An error without a version keeps what arrapi knows of the server

- **If a test of yours counts the requests arrapi sends**, it can expect fewer. Sonarr 4 sends some of its own errors without `X-Application-Version`, such as the 404 for a series that is gone, and a proxy's error page has none either. After such an answer arrapi asked the server for its version again, two requests or more. Now an error without a version changes nothing. arrapi asks again after an answer that names another version, and after a success that carries none. A failed `Info` no longer makes the next call ask again either.

## An ID of 0 is an error, and a library over 64 MiB can be read

- **If you call `SeriesByID` or `MovieByID` with 0 or less**, you now get an error before anything is sent. The server was asked before, and its 404 read as "not there". `Episodes`, `EpisodesWithFiles`, `EpisodeFiles`, `HistoryForSeries`, `HistoryForMovie`, `RescanSeries` and `RescanMovie` refuse such an ID too.
- **If you handle an item with ID 0**, that code can go. An item the server sends without an ID now makes the whole answer an `*arrapi.DecodeError`. A file inside an episode or a movie is not checked.
- **If you handle an `*arrapi.ResponseTooLargeError` from `Series` or `Movies`**, it now means over 1 GiB for the library, or over 1 MiB for one series or movie, where it meant over 64 MiB.

## Every error has a kind, and texts leave out what the server chose

- **If you sort arrapi's errors yourself**, `arrapi.KindOf(err)` can do it: it returns one `arrapi.ErrorKind`, and its `String()` is a word for a log field. The table is in [Kinds of errors](request-behavior.md#kinds-of-errors). The error types stay as they are.
- **If you show arrapi's own text for a refused redirect**, add the address yourself. The text says `redirect to another address refused`, or `redirects to https on the same host: change the url to https, and check its port`. The address is in the `Origin` and `URL` of the `*arrapi.RedirectRefusedError`, as before.
- **If you show arrapi's own text for a changed server**, it no longer names the two versions. They are in the `From` and `To` of the `*arrapi.ServerChangedError`, as before.
- **If a search or an alert reads the `error` attribute of arrapi's log records**, change its words. `server_changed` is now `changed`. `too_large`, `decode` and `no_id` are now `bad_answer`. `status` is now `transient`, or `rate_limited` for a 429. `transport` is now `no_answer`, or `canceled` when you ended the call.
- `UnsupportedReason`, `CheckReason`, `GrabReason` and `RedirectReason` now print a word such as `wrong_app` where they printed a number.

New beside it: `arrapi.ValidKey(key)` tells whether a key has the form that `New` takes, so a form can check it before it saves.

## The history of a second comes whole

`HistorySince` left out most records of the very second you asked for. It now returns them all.

- **If you continue from the last record's `Date`**, skip the records you already know by `ID`. The records of that second now come again with every call, until a newer one arrives.

## Upgrading from v4.0.0-dev.62

### arrapi requires httpclient v2.0.0-dev.24

- arrapi now requires at least `github.com/cplieger/go/httpclient/v2` v2.0.0-dev.24, so your module builds with it too. Code that only calls arrapi and matches its errors with `errors.Is` and `errors.As` changes nothing.
- An error that a transport you pass with `WithHTTPClient` or a `WithProxy` function returns is read by httpclient's new rules. A join whose other branch is not transient is no longer retried beside an attempt timeout or a proxy failing on its side, and an error too large to read whole is never retried.
- `httpclient.ProxyConnectErrorOf` and `errors.As` on an arrapi error can return a fresh copy on each call. Compare its `ProxyConnectReason()` and its fields, never its pointer.
- For code that calls httpclient itself, follow the section "Each failed attempt is read once, and every answer comes from that read" of httpclient's [migrating notes](https://github.com/cplieger/go/blob/dev/httpclient/docs/migrating.md#each-failed-attempt-is-read-once-and-every-answer-comes-from-that-read). It asks for `errors.As` in place of a type assertion on a `LogSafeError` result or a `GetBytes` status error, and for `errors.Is` in place of `==` on a reduced error. Under `WithAttemptTimeout`, return the deadline itself.

## Upgrading from v4.0.0-dev.60

### A transport failure names its class, not its cause's words

arrapi requires `github.com/cplieger/go/httpclient/v2` v2.0.0-dev.20, which builds a reduced transport cause's text from types alone. The text of a failed request, a failed body read or a request arrapi could not build names the class the cause's type gives, such as `connection refused`, `unexpected EOF` or `transport failure`, and no longer the words of an error your transport or net/http returned.

- Code that matched the text of a transport error matches `httpclient.CauseOf(err)` instead, or a sentinel or errno with `errors.Is`. `errors.Is` matches an error value of yours by identity, but no longer asks a foreign error's own `Is` method.
- `errors.As` to a `*net.OpError`, a `*net.DNSError` or an `*os.SyscallError` reaches httpclient's copy: a `*net.OpError` keeps `Op` and `Net` and has no addresses, and a `*net.DNSError` has no `Name`. Code that read an address or a host name from one records it in its own transport or dialer, before the error reaches arrapi.

## Upgrading from v4.0.0-dev.33

### A cut JSON status answer has its own reason

A status path can answer HTTP 200 with a JSON media type and a body that arrapi reads whole, within its cap, and that is not valid JSON, because the server or a proxy cut or broke it. That answer is now an `*arrapi.UnsupportedAPIError` with `ReasonDamagedAnswer`, where it had `ReasonNotAPI`. Its text names the server or the proxy instead of the base path. `Err` still holds the `*arrapi.DecodeError`. `ReasonNotAPI` now covers every other status answer arrapi cannot use: a web page, another API's JSON, JSON naming no application or version, or a body over the cap. This reaches a caller that switches on `Reason`, and a caller that told a cut answer apart under `ReasonNotAPI`. Replace that check with the new reason, and keep every `ReasonNotAPI` answer, over-cap ones included, on your not-API path.

```go
// Before.
if ue, ok := errors.AsType[*arrapi.UnsupportedAPIError](err); ok && ue.Reason == arrapi.ReasonNotAPI {
	de, decoded := errors.AsType[*arrapi.DecodeError](ue.Err)
	_, cut := errors.AsType[*json.SyntaxError](ue.Err)
	if decoded && cut && isJSONMediaType(de.ContentType) {
		return errServerFault
	}
	return errWrongBasePath
}

// Now.
if ue, ok := errors.AsType[*arrapi.UnsupportedAPIError](err); ok {
	switch ue.Reason {
	case arrapi.ReasonDamagedAnswer:
		return errServerFault
	case arrapi.ReasonNotAPI:
		return errWrongBasePath
	}
}
```

`sonarr.Check` and `radarr.Check` report every such answer as `CheckServer`. Three of them read as `CheckNotArrAPI` before: an answer whose shown media type your key redacted, one whose media type was over 64 bytes, and one whose syntax error rendered your key. `CheckError.Error` now renders the `ReasonDamagedAnswer` text where it rendered the `*arrapi.DecodeError`'s.

Check: point a detection at a server whose status path answers HTTP 200 with `Content-Type: application/json` and the body `{"appName":"Son`, and expect `ReasonDamagedAnswer`.

## Upgrading from v4.0.0-dev.12

### A proxy reason is a typed constant

`ProxyConnectReason()` on the `*httpclient.ProxyConnectError` returns the type `httpclient.ProxyConnectReason`, where it returned a `string`, so a comparison with a string literal no longer compiles. Compare with the constants, and call `String()` where you need the label, which is unchanged.

```go
// Before.
if pce, ok := httpclient.ProxyConnectErrorOf(err); ok && pce.ProxyConnectReason() == "proxy_auth_required" {
	return errProxyLogin
}

// Now.
if pce, ok := httpclient.ProxyConnectErrorOf(err); ok && pce.ProxyConnectReason() == httpclient.ProxyAuthRequired {
	return errProxyLogin
}
```

A SOCKS5 proxy's refusal, and an `http` proxy that closes the connection before it answers the `CONNECT`, are an `*httpclient.ProxyConnectError` too, where they read `transport failure` and `unexpected EOF`. A SOCKS5 proxy failing on its side, or closing the connection during its handshake, is now retried within the call's attempts. This reaches a caller that told those failures apart by their text.

Check: point `WithProxy` at a proxy that answers `CONNECT` with 407 and expect `httpclient.ProxyAuthRequired`.

## Upgrading from v4.0.0-dev.10

### A refused proxy tunnel is typed

Through `WithProxy`, a proxy's refusal of the tunnel to an `https` base URL is an `*httpclient.ProxyConnectError` where it was an error that read `transport failure`, and a 5xx refusal is now retried within the call's attempts. This reaches a caller that told a proxy's refusal apart by that text or by the net/http error under it.

```go
// Now: read the reason.
if pce, ok := httpclient.ProxyConnectErrorOf(err); ok {
	log.Printf("the proxy refused the connection: %s", pce.ProxyConnectReason())
}
```

Check: point `WithProxy` at a proxy that answers `CONNECT` with 407 and expect the reason `proxy_auth_required`.

## Upgrading from v3 to v4

The module path is `github.com/cplieger/arrapi/v4`, and `sonarr.New`, `radarr.New`, `sonarr.Check` and `radarr.Check` take the API key as a `masked.Secret` from `github.com/cplieger/go/masked`. `arrapi.APIKey` is gone.

```go
import (
	"github.com/cplieger/arrapi/v4/sonarr"
	"github.com/cplieger/go/masked"
)

// Before: c, err := sonarr.New(baseURL, arrapi.APIKey(key))
c, err := sonarr.New(baseURL, masked.NewSecret(key))
```

Change every `github.com/cplieger/arrapi/v3` import to `/v4`, then run `go get github.com/cplieger/arrapi/v4@<tag>` and `go mod tidy`. Wrap the key where it enters your program, such as where you read its environment variable or settings field, and hold the `masked.Secret` from there on.

This reaches every caller. A `masked.Secret` prints no key through either route an `APIKey` leaked through. `fmt` and `slog`'s text handler show an unexported field holding one as an address or masked bytes, and `encoding/json`, `slog`'s JSON handler included, writes `[redacted]` for an exported field and leaves an unexported one out. It has no JSON decoder, so a settings type that stored an `APIKey` and read it back keeps a `string` field and wraps it with `masked.NewSecret` when it builds the client. Key validation is unchanged: an empty key and a key holding anything but letters, digits, `.`, `_` and `-` are refused as before.

Check: build, then log the struct that holds your key and expect no key in the line: `[redacted]` where the key is an exported field, an address or masked bytes where it is an unexported one.

## Upgrading from v3.2.0-dev.23

Four changes land together: an observer's type moves to `httpclient/v2`, a refused redirect is arrapi's own error, a `*StatusError`'s text no longer carries the server's words, and an `*UnsupportedAPIError`'s text no longer carries a version, a generation token or an application name arrapi does not read.

### An observer comes from `httpclient/v2`

`WithObserver` still takes an `httpclient.Observer`, now from `github.com/cplieger/go/httpclient/v2`. `Observer`, `Attempt` and `Outcome` are unchanged, so for those three only the import path moves. Other httpclient API did change in v2, so if your code touches more of it than the observer, read httpclient v2's own upgrade notes: `StatusError.RetryAfter` and its request origin became methods, its `URL` field is gone, and `Cause.UnmarshalText` now answers `ErrUnknownCause` for a name it does not know.

```go
// Before.
import "github.com/cplieger/go/httpclient"

// Now.
import "github.com/cplieger/go/httpclient/v2"
```

This reaches any caller that passes `WithObserver`, reads `httpclient.Attempt` or `httpclient.Outcome`, or builds a transport with `httpclient.CATransport`. A caller that observes nothing imports httpclient nowhere and has nothing to change.

Check: build your app and expect no unresolved `httpclient` import. `go mod tidy` then drops `github.com/cplieger/go/httpclient` from your `go.mod`, unless something else in your build still requires v1.

### A refused redirect is an `*arrapi.RedirectRefusedError`

arrapi refuses a redirect to another origin, an upgrade to `https`, a downgrade to `http` and the 6th hop with its own error. It wraps nothing, so `*httpclient.RedirectRefusedError` is no longer reachable from it.

```go
// Before.
if refused, ok := errors.AsType[*httpclient.RedirectRefusedError](err); ok {
	log.Printf("refused %s: %v", refused.Origin, refused.Reason)
}

// Now, comparing Reason against the constant instead of printing it.
if refused, ok := errors.AsType[*arrapi.RedirectRefusedError](err); ok {
	if refused.Reason == arrapi.RedirectHTTPSUpgrade {
		log.Printf("refused %s: configure %s instead", refused.Origin, refused.URL)
	}
}
```

`Reason` is `arrapi.RedirectOtherOrigin`, `arrapi.RedirectHTTPSUpgrade` or `arrapi.RedirectTooMany`. A scheme or port is part of an origin, so a downgrade to `http` reads as `arrapi.RedirectOtherOrigin`. `Reason` has no `String` method, so compare it rather than printing it. `Path`, `Origin`, `URL` and `Followed` carry the request path, the refused target's origin, the URL to configure on an upgrade, and how many redirects were followed before the refused one. No error arrapi returns reaches an httpclient error type any more, so a match on one of those types now never fires.

Check: point a client at a URL that redirects to another host and expect the match above to find the refusal and name the origin.

### A `*StatusError`'s text names the path and the status alone

`Error()` renders `arrapi: <path>: HTTP <code>` and stops. The server's words stay on the fields, which a caller reads when it means to show them.

```go
// Before: the message, else the body, was appended to the text.
fmt.Println(err)

// Now: read the field you want to show.
if se, ok := errors.AsType[*arrapi.StatusError](err); ok {
	detail := se.Message
	if detail == "" {
		detail = se.Body
	}
	fmt.Printf("%v: %s\n", se, detail)
}
```

This reaches any caller that showed `err.Error()` to a person and relied on the server's sentence being in it, and any caller logging with `WithLoggedErrorText(true)`, whose records no longer carry an error answer's message or body.

Check: ask the server for a path it refuses and expect the text to end at the status, with the server's sentence on `Message` or `Body`.

### An `*UnsupportedAPIError`'s text carries no value the server sent

The text renders an API generation or an application name only where it is identical to one arrapi declares, `arrapi.APIv3`, `arrapi.APIv5`, `arrapi.AppSonarr` or `arrapi.AppRadarr`. A server version never renders, a generation token arrapi does not read never renders, and the deprecated list is gone from the text.

```go
// Now: read the fields for the values the server reported.
if ue, ok := errors.AsType[*arrapi.UnsupportedAPIError](err); ok {
	fmt.Printf("%v (app %q, version %q, current %q, deprecated %v)\n",
		ue, ue.App, ue.Version, ue.Current, ue.Deprecated)
}
```

`arrapi.AppSonarr` and `arrapi.AppRadarr` are new, beside `arrapi.APIv3` and `arrapi.APIv5`, so a caller can compare `App`, `Want` and `Current` against the values arrapi matches on.

Check: put a Prowlarr behind the URL and expect the text to read `arrapi: the URL does not answer as Sonarr`, with `Prowlarr` on `App`.

## Upgrading from v3.2.0-dev.20

Six changes land together: a base URL may no longer carry credentials, an `arrapi.APIKey` no longer prints, a failed command says whether the server may have run it, a nil option is ignored instead of panicking, `WebURL` drops user info, and a redirect hook of yours can no longer move a request to another origin.

### A base URL carrying a user name or password is refused

`sonarr.New`, `radarr.New`, `sonarr.Check` and `radarr.Check` refuse a base URL that holds user info, before any request.

```go
// Before: accepted, and the user info was never sent anywhere.
c, err := sonarr.New("https://user:pass@sonarr.local:8989", key)

// Now: the host alone, with the API key in the argument that already carries it.
c, err := sonarr.New("https://sonarr.local:8989", key)
```

This reaches any caller whose base URL comes from a value a person types, such as a settings field or a configuration file, because whatever is typed arrives here. Sonarr and Radarr authenticate with the API key alone, so no deployment needs the user info kept. The refusal names the fault and the remedy in words and renders no part of the URL, so a start-up log records no password.

Check: start with a base URL shaped `https://user:pass@host` and expect construction to fail, with the password absent from the message your app shows.

### An `arrapi.APIKey` prints `[redacted]`

An `APIKey` renders `[redacted]` through every `fmt` verb and through `slog`, alone or in an exported field, a slice or a map that `fmt` prints. A struct that keeps the key in an unexported field still prints it, since `fmt` calls no method there, and `slog`'s JSON handler writes the key of a struct attribute holding one, since the JSON form is the key itself.

```go
slog.Info("configured", "key", key)  // before: the key; now: [redacted]
req.Header.Set("X-Api-Key", string(key)) // the key, where you mean it
```

This reaches any caller that logs, prints or dumps a value holding the key. The JSON form does not change: `json.Marshal` of an `APIKey` still writes the key itself, and `json.Unmarshal` still reads it back, so a settings file an earlier version wrote still loads.

Check: log your client's `APIKey` itself at start-up and expect `[redacted]`.

### A failed command says whether the server may have run it

`arrapi.ErrCommandNotSent` is new. A command's error wraps it only when the request provably never left the client, so the command certainly did not run. `arrapi.ErrCommandOutcomeUnknown`, which already existed, covers every failure that may have reached the server.

```go
if _, err := c.RescanSeries(ctx, id); err != nil {
	switch {
	case errors.Is(err, arrapi.ErrCommandNotSent):
		// certainly not run: send it again, or report the connection fault
	case errors.Is(err, arrapi.ErrCommandOutcomeUnknown):
		// may have run: do not send it again
	}
}
```

`ErrCommandOutcomeUnknown` now also covers a command answered with a 502 or 504 that carries no `X-Application-Version`, which it did not before. An intermediary writes those about an exchange it may have forwarded, so a caller that read such an answer as the server's own refusal, through its `*arrapi.StatusError`, takes the outcome-unknown path instead and must not send the command again.

Each sentinel wraps the cause, so `errors.As` still reaches the `*arrapi.StatusError` or `*arrapi.ServerChangedError` underneath, and no read, by-id read or interactive search wraps either: a GET's repeat is safe. [Commands](request-behavior.md#commands) lists which failure gets which.

Both verdicts answer for the command's own request. A command runs a fresh detection first, so a client pointed at a closed port fails in that detection and returns the probe's error, which carries neither sentinel.

Check: pass `WithHTTPClient` an `*http.Client` on an `*http.Transport` that sets `DisableKeepAlives`, whose `DialContext` refuses connections once the detection's probe has answered, then expect `ErrCommandNotSent` from a rescan. Keep-alives have to be off, or the command reuses the connection the probe left in the transport's pool, dials nothing and reaches the server.

### A nil option is ignored

`sonarr.New`, `radarr.New` and both `Check` functions skip a nil option instead of panicking, so a slice built by conditional appends needs no filtering.

```go
var opts []sonarr.Option
if timeout > 0 {
	opts = append(opts, sonarr.WithTimeout(timeout))
}
opts = append(opts, observerOption(cfg)) // nil when the app observes nothing
c, err := sonarr.New(url, key, opts...)
```

Check: pass a nil option among real ones and expect a client rather than a panic.

### `WebURL` drops user info

`Series.WebURL` and `Movie.WebURL` re-render the base URL you pass them without its user info, so a link you put in a page or a message carries no credential. A base URL with no user info gives the same string as before, byte for byte, and one that does not parse gives `""`, as an empty base URL already did.

Check: call `WebURL` with `https://user:pass@sonarr.local:8989` and expect a link under `https://sonarr.local:8989`.

### A redirect hook of yours cannot change the origin

A `CheckRedirect` on a client you pass to `WithHTTPClient` still runs after arrapi's own redirect rules, and the hop it allows is now checked against those rules again. A hook that rewrites `req.URL` in place to another scheme, host or port has that hop refused, so the API key cannot follow it. A hook that only refuses more, or that leaves the request alone, behaves as before.

Check: set a `CheckRedirect` that rewrites `req.URL` to another host and expect the call to fail with no request arriving there.
