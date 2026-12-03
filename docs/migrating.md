# Upgrading between dev releases

This page documents the changes a caller must act on when moving off `v3.2.0-dev.20`, the dev tag these changes land after. It is not a history of the lane: earlier dev releases have no section here. Pin one exact dev tag of `github.com/cplieger/arrapi/v3`, and read the section below before you move that pin.

## Upgrading from v3.2.0-dev.20

Five changes land together: a base URL may no longer carry credentials, an `arrapi.APIKey` no longer prints, a nil option is ignored instead of panicking, `WebURL` drops user info, and a redirect hook of yours can no longer move a request to another origin.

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

An `APIKey` renders `[redacted]` through every `fmt` verb, inside a struct that holds one, and through `slog`. A string conversion is the only route to the key.

```go
slog.Info("configured", "key", key)  // before: the key; now: [redacted]
req.Header.Set("X-Api-Key", string(key)) // the key, where you mean it
```

This reaches any caller that logs, prints or dumps a value holding the key. The JSON form does not change: `json.Marshal` of an `APIKey` still writes the key itself, and `json.Unmarshal` still reads it back, so a settings file an earlier version wrote still loads.

Check: log a value holding your client's key at start-up and expect `[redacted]`.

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
