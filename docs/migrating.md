# Upgrading

This page lists, newest first, what each major version and each dev release asks of a caller. It is not a history of the lane: a dev release that asks nothing of a caller has no section here. Pin one exact dev tag of `github.com/cplieger/arrapi/v4`, and read every section above your current pin before you move it.

## The requests go through outbound

arrapi now needs `github.com/cplieger/go/core` and `github.com/cplieger/go/outbound` in place of `go/masked`, `go/httpclient/v2` and `go/textsafe`. Its own request code, options and transport errors are gone, and so is what no known app used. `releasename` is unchanged.

Making a client:

- `New` takes the `http.Client` that carries the requests: `sonarr.New(url, key)` becomes `sonarr.New(address, key, httpclient.New(30*time.Second))`, and `masked.NewSecret` comes from `core/masked`. The same holds for `radarr.New`.
- `WithProxy(fn)` becomes a setting of that client: `httpclient.New(30*time.Second, httpclient.WithProxy(fn))`. `WithHTTPClient(c)` is that argument.
- `WithMaxAttempts`, `WithBaseDelay`, `WithLogger` and `WithObserver` come from `httpclient` and are passed to `New` as before.
- `WithTimeout` is gone. The client's own `Timeout` bounds one try, and the context the whole call. A search for releases can take minutes: give it a client with a longer `Timeout`.
- `WithLoggedErrorText` is gone: the text of no error holds what the server wrote. A refusal keeps it for `(*rest.RefusedError).Said`; never log that.
- A `CheckRedirect` of your `http.Client` is not used. A read follows a redirect only below the address you gave, and everything else none.
- `New` takes a key with any printable character but a space.
- `Close` is gone. The connections are those of your `http.Client`.
- Ask `client.Unencrypted()` once and say it in your own log.

The version of the server:

- `Info` is `arrapi.Info` for both packages. `InstanceName` is `Name`. `Started` and `DataFolder` are new. `Deprecated` is gone.
- `Features` is gone: every flag was true from Sonarr 5 alone, so ask `info.API == arrapi.APIv5`.
- What the client found out counts for a minute. `Grab` and the searches for releases ask in any case.
- `Pin`, `Pinned` and `ServerChangedError` are gone. Call `Info` before and after a long reading, and read again if `Version`, `API` or `Started` differ. An update in between can also make a call fail like any other.
- `Check` is gone: make a client and call `Info`. [Checking an address and a key](errors.md#checking-an-address-and-a-key) says what each error means.
- The header `X-Application-Version` is not read any more, so a proxy may drop it.

Calls:

- `MediaCover(ctx, id, "poster.jpg", limit)` is `Poster(ctx, id)`, with a limit of 128 MiB. `ContentType` is read from the picture. `MediaCoverURL` and the other pictures are gone.
- `SeasonReleases(ctx, sonarr.SeasonRef{SeriesID: id, Number: n})` is `SeasonReleases(ctx, id, n)`.
- `Commands`, `SeriesSearch`, `SeasonSearch`, `EpisodeSearch` and `MoviesSearch` are gone, with `Command`, `CommandStatus` and `SeasonRef`.
- An id below 1 is refused with `arrapi.ErrArgument` by every call.

Types:

- `OriginalLanguage`, `Language` and `Translation.Language` are the name of the language as a string, "" for none. `arrapi.Language` is gone.
- These fields are gone: `Type`, `Seasons` and `Monitored` of `Series`, `Monitored` of `Episode` and `Movie`, `Source` of `HistoryRecord`, and `CommentURL`, `CustomFormatScore`, `Weight` and `Flags` of `Release`, with their types and constants. The list of releases is still in the server's order.
- A list that is empty can be nil or not. Ask for its length.

Errors:

- `*arrapi.StatusError` becomes `*httpclient.StatusError`, whose `Code` you read. `Message` and `Body` are gone. The path stands in the text of the error around it.
- `*arrapi.UnsupportedAPIError` becomes a `*rest.AnswerError` with the `Field` `/appName` or `/version`. `*arrapi.DecodeError` is a `*rest.AnswerError` too, whose `Field` names the place.
- `*arrapi.ResponseTooLargeError` and `*arrapi.RedirectRefusedError` become the types of the same name in `httpclient`. The second no longer tells the address to use.
- `*arrapi.CheckError` and `CheckReason` are gone, see above.
- `*arrapi.GrabError` is now every refusal of a grab. `Reason` is 0 for one the server does not explain, where the error was a plain `*StatusError`. `Err` is an `error`.
- `arrapi.ErrCommandNotSent` becomes `rest.ErrNotSent`. `arrapi.ErrCommandOutcomeUnknown` is gone. After a `Grab`, any error but `*GrabError`, `rest.ErrNotSent` and `ErrArgument` leaves open what happened.
- A 429 is tried again only with `httpclient.WithRateLimitRetry`.
- A row without its id, or a file or root folder without its path, makes the whole list an error.
- An address `New` refuses is `rest.ErrAddress`, a key `arrapi.ErrKey`.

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

## Upgrading from v4.0.0-dev.1

### A decode error names no byte position

`DecodeError.Error()` reads `invalid JSON` where it read `invalid JSON at byte N`, and the `*json.SyntaxError` and `*json.UnmarshalTypeError` that `Unwrap` returns carry an `Offset` of 0, since the answer's bytes choose that position. This reaches a caller that renders `Offset` or reads the byte position out of the text.

```go
// Before.
if se, ok := errors.AsType[*json.SyntaxError](err); ok {
	log.Printf("invalid JSON at byte %d", se.Offset)
}

// Now: Offset is always 0, so leave it out.
if _, ok := errors.AsType[*json.SyntaxError](err); ok {
	log.Print("invalid JSON")
}
```

Check: point a read at a server whose answer is not JSON and expect `invalid JSON` with no byte position.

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

Each sentinel wraps the cause, so `errors.As` still reaches the `*arrapi.StatusError` or `*arrapi.ServerChangedError` underneath, and no read, by-id read or interactive search wraps either: a GET's repeat is safe.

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
