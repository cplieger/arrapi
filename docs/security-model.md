# How arrapi protects the API key

This page lists every rule the clients of `sonarr` and `radarr` follow to keep the API key and the server's details private. It is for developers reviewing arrapi before use.

- The key goes in the `X-Api-Key` header only, never in a query string.
- `New` refuses an empty key and a key holding a space or any byte outside printable ASCII.
- `New` accepts only an `http://` or `https://` address with a host. It refuses one with a user, a password, a query or a fragment.
- A read follows a redirect only below the address you gave, its path included, and a rescan, a grab and a search for releases follow none. So the key reaches no other server and no other app behind the same proxy, and nothing is grabbed twice.
- `Unencrypted` reports an `http://` address of another machine, where the key crosses the network in the clear. `localhost`, a loopback address and a name without a dot, such as the container name `sonarr`, count as this machine.
- The key is a [masked](https://pkg.go.dev/github.com/cplieger/go/core/masked) `Secret`. Printing, logging or JSON-encoding the key, a `Client` or a struct holding one never shows it.
- The text of an error shows no key, address, argument or anything of an answer. It names the method, the route as it is written, and the rule or cause that failed. An error taken out of it with `errors.As` or `errors.Unwrap`, such as a `*net.DNSError` or what the JSON reader said, can: log the error of the call itself.
- The download and magnet links of a `Release` are never read, since they can hold a key of an indexer or a tracker. The server grabs by the `GUID`. A `GUID` or an `InfoURL` can be such a link too, so do not log them.
- `WebURL` drops a user and a password from the address you give it.
- An answer is read to at most 128 MiB.

Names, titles, paths and messages in the results are the server's text as it came. Escape them where you show them.

The `http.Client` you pass decides about certificates and the proxy. `httpclient.New` from outbound checks certificates against the system's store, and `httpclient.CATransport` against a private CA. Over an `http://` address the key reaches a proxy in the clear, so keep a local server out of it, for example in `NO_PROXY`.

Go's own HTTP/2 transport may send a write again when the server refuses a stream before processing it.
