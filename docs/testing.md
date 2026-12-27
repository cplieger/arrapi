# Testing with arrtest

This page is for developers who test code that reads Sonarr or Radarr through arrapi. It covers `arrtest`, a stand-in for the two servers in this module. arrapi runs the tests of its recorded answers on it.

## Start a server

`arrtest.New` serves answers that arrapi recorded from a real Sonarr 4, Sonarr 5 or Radarr, without names, paths and dates of the people who ran them. Each Sonarr has one series with its episodes and files, and Radarr has two movies. The history is a sample, and its records name series and movies that the recording does not have.

```go
func TestTitles(t *testing.T) {
	srv := arrtest.New(t, arrtest.Sonarr5)
	c, err := sonarr.New(srv.URL(), masked.NewSecret("any-key"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	list, err := c.Series(t.Context())
	if err != nil || len(list) != 1 {
		t.Fatalf("Series() = %d series, %v", len(list), err)
	}
}
```

- `URL()` opens a socket on the loopback address at its first call.
- `Client()` reaches the same server without a socket. Pass it with `sonarr.WithHTTPClient` or `radarr.WithHTTPClient`. It works inside a `testing/synctest` bubble when you call `New` inside the bubble.
- A request that has no answer gets a 404 with the server's version, as the real servers answer for an item they do not have, and the test's log names it. `SeriesByID`, `MovieByID` and `MediaCover` read that 404 as "not there", so look at the log when a test finds something gone. Every other call returns it as an error.

A new version of arrapi can bring new recordings. If a test of yours depends on what a recording holds, keep a recording of your own.

## Use a recording of your own

`arrtest.Load(t, os.DirFS("testdata/sonarr"))` serves a folder of yours. It needs two files beside the recorded bodies:

- `system-status.json`, the server's answer to `/api/v3/system/status` or `/api/v5/system/status`. Every answer carries its `version`.
- `answers.json`, the list of answers:

```json
[
 {"path": "/api", "file": "api.json"},
 {"path": "/api/v5/system/status", "file": "system-status.json"},
 {"path": "/api/v5/episode", "query": "seriesId=7", "file": "episodes-7.json"},
 {"path": "/api/v5/history/since", "query": "date=*", "file": "history.json"},
 {"path": "/api/v5/series/999", "status": 404, "noVersion": true}
]
```

A query must be the one arrapi sends, and `*` stands for any value. `status` is 200 and `contentType` is JSON unless you set them. `noVersion` leaves out `X-Application-Version`, as Sonarr 4 does in some of its errors. `Body(name)` returns a recorded file.

`Load` fails the test when a file holds a name that keys and passkeys often go by, such as `apikey` or `passkey`. It knows the common names only, so look through a recording yourself before you publish it.

## Put your own answer in front

`Handle(path, func)` answers a path from then on, for every method and query. A path that ends in `/` stands for everything below it.

```go
srv.Handle("/api/v5/command", func(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		srv.Answer(w, r)
		return
	}
	srv.Write(w, http.StatusCreated, []byte(`{"id": 7}`))
})
```

Inside the function, `Write` sends a status and a body with the server's version, and `Answer` sends the recorded answer. The function can also fail as a server does:

- Wait for `r.Context().Done()` for an answer that never comes.
- Write a part of the body, flush it with `http.NewResponseController(w).Flush()` and `panic(http.ErrAbortHandler)` for an answer that breaks off.
- Call `w.WriteHeader(http.StatusBadGateway)` alone for the error of a proxy, which has no version.

## Change the server under your test

- `SetVersion("5.0.0.9999")` gives every later answer another version, as after an upgrade. The bodies stay as recorded, so `Info` still shows the recorded version.
- `RequireKey("new-key")` answers 401 to every later request with another key.
- `DropAfter("/api/v5/system/status")` returns an `*http.Client` whose connections are refused once that path is asked the next time. A command after it is certainly not sent.
- `Requests()` lists what the server was asked, with the key of each request and the body of each command.
