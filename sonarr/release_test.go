package sonarr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/go/core/masked"
)

// linkSecret is the value every downloadUrl and magnetUrl of the built release fixtures
// holds, standing in for an indexer key or a tracker passkey.
const linkSecret = "LINKSECRET0451"

// builtReleases returns the hand-built release search answer of the engine at prefix.
func builtReleases(t *testing.T, prefix string) string {
	t.Helper()
	dir := map[string]string{sonarrV4Prefix: dirSonarrV4APIv3, sonarrV5Prefix: dirSonarrV5APIv5}[prefix]
	b, err := os.ReadFile(filepath.Join("..", "testdata", "built", dir, "releases.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// releasesWant is what both built fixtures hold, read from Sonarr's ReleaseResource
// mappers: an approved season pack mapped onto two episodes, a rejected Usenet release
// with no info link or hash, and a temporarily rejected release mapped onto no series.
var releasesWant = []Release{
	{
		GUID: "g-1", Indexer: "indexer-1", Title: "Code.Geass.S01.1080p.BluRay.x264-GRP", Quality: "Bluray-1080p",
		InfoHash: "hash-1", InfoURL: "info-1", CommentURL: "comment-1",
		MappedEpisodes: []ReleaseEpisode{
			{ID: 411, SeasonNumber: 1, EpisodeNumber: 1, Absolute: 1},
			{ID: 412, SeasonNumber: 1, EpisodeNumber: 2, Absolute: 2},
		},
		Size: 1_001_000_000, IndexerID: 3, CustomFormatScore: 150, MappedSeriesID: 41, Weight: 0,
		Flags: FlagScene | FlagFreeleech25, Approved: true,
	},
	{
		GUID: "g-2", Indexer: "indexer-2", Title: "Code.Geass.S01E01.720p.HDTV.x264-OTHER", Quality: "HDTV-720p",
		CommentURL:     "comment-2",
		Rejections:     []string{"Quality not wanted in profile", "Not an upgrade for existing episode file(s)"},
		MappedEpisodes: []ReleaseEpisode{{ID: 411, SeasonNumber: 1, EpisodeNumber: 1}},
		Size:           1_002_000_000, IndexerID: 4, CustomFormatScore: -10, MappedSeriesID: 41, Weight: 1,
		Rejected: true,
	},
	{
		GUID: "g-3", Indexer: "indexer-1", Title: "Unknown.Show.S01E01.1080p.WEB-DL", Quality: "WEBDL-1080p",
		InfoHash:   "hash-3",
		Rejections: []string{"Waiting for better quality release"},
		IndexerID:  3, Weight: 2, Flags: FlagFreeleech, TemporarilyRejected: true,
	},
}

func wantReleases(t *testing.T, got, want []Release) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("releases =\n%#v\nwant\n%#v", got, want)
	}
}

// releaseSearches are the two public searches and the request each sends.
var releaseSearches = map[string]struct {
	search func(context.Context, *Client) ([]Release, error)
	query  string
}{
	"SeasonReleases": {
		func(ctx context.Context, c *Client) ([]Release, error) {
			return c.SeasonReleases(ctx, SeasonRef{SeriesID: 41})
		},
		"?seasonNumber=0&seriesId=41",
	},
	"EpisodeReleases": {
		func(ctx context.Context, c *Client) ([]Release, error) { return c.EpisodeReleases(ctx, 7) },
		"?episodeId=7",
	},
}

func TestReleaseSearchSendsOneRequestAfterAFreshDetection(t *testing.T) {
	for engineName, tc := range sonarrEngines {
		prefix := tc.prefix
		for name, s := range releaseSearches {
			t.Run(engineName+" "+name, func(t *testing.T) {
				f := tc.serve(newFake())
				c := newClient(t, f)
				cached(t, c, f)
				f.on("GET "+prefix+"/release", ans(200, tc.version, builtReleases(t, prefix)))
				got, err := s.search(t.Context(), c)
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				wantReleases(t, got, releasesWant)
				wantURIs(t, f, join(tc.detect, []string{"GET " + prefix + "/release" + s.query})...)
			})
		}
	}
}

func TestReleaseSearchIsNeverResent(t *testing.T) {
	for engineName, tc := range sonarrEngines {
		prefix := tc.prefix
		search := "GET " + prefix + "/release"
		for name, s := range releaseSearches {
			t.Run(engineName+" "+name, func(t *testing.T) {
				for answerName, a := range map[string]struct {
					step  step
					check func(*testing.T, error)
				}{
					"an attributed 500": {ans(500, tc.version, `{"message":"Episode search failed"}`), func(t *testing.T, err error) {
						se := wantStatus(t, err, 500)
						if !se.Attributed || se.Message != "Episode search failed" {
							t.Errorf("StatusError = %+v, want the attributed 500 with Sonarr's message", se)
						}
					}},
					"a header-less 500": {ans(500, "", `{"message":"Episode search failed"}`), func(t *testing.T, err error) {
						if se := wantStatus(t, err, 500); se.Attributed {
							t.Error("a header-less 500 reads as attributed")
						}
					}},
					"an attributed 429":     {ans(429, tc.version, ""), func(t *testing.T, err error) { wantStatus(t, err, 429) }},
					"a header-less 503":     {ans(503, "", ""), func(t *testing.T, err error) { wantStatus(t, err, 503) }},
					"another version's 200": {ans(200, "9.0.0.1", builtReleases(t, prefix)), func(t *testing.T, err error) { wantChanged(t, err) }},
					"a header-less 200": {ans(200, "", builtReleases(t, prefix)), func(t *testing.T, err error) {
						wantUnsupported(t, err, arrapi.ReasonNoVersionHeader)
					}},
					"a dial failure": {dialFails, func(t *testing.T, err error) {
						if err == nil {
							t.Fatal("a failed dial returned no error")
						}
					}},
				} {
					t.Run(answerName, func(t *testing.T) {
						f := tc.serve(newFake())
						c := newClient(t, f)
						cached(t, c, f)
						f.on(search, a.step)
						got, err := s.search(t.Context(), c)
						a.check(t, err)
						if got != nil {
							t.Errorf("releases = %v on a failed search, want nil", got)
						}
						if n := count(f, search); n != 1 {
							t.Errorf("sent %d searches, want 1", n)
						}
					})
				}
			})
		}
	}
}

func TestReleaseHoldsNoDownloadLink(t *testing.T) {
	for engineName, tc := range sonarrEngines {
		prefix := tc.prefix
		t.Run(engineName, func(t *testing.T) {
			answer := builtReleases(t, prefix)
			if n := strings.Count(answer, linkSecret); n < 4 {
				t.Fatalf("the fixture holds %d link sentinels, want one per downloadUrl and magnetUrl", n)
			}
			c, f := engineClient(t, engineCases()[engineName])
			f.on("GET "+prefix+"/release", ans(200, tc.version, answer))
			got, err := c.EpisodeReleases(t.Context(), 7)
			if err != nil || len(got) == 0 {
				t.Fatalf("EpisodeReleases = (%v, %v), want the fixture's releases", got, err)
			}
			if s := fmt.Sprintf("%#v", got); strings.Contains(s, linkSecret) {
				t.Error("a release's Go-syntax form holds a download or magnet link")
			}
			b, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(b), linkSecret) {
				t.Error("a release's JSON form holds a download or magnet link")
			}
		})
	}
}

func TestReleaseTypesDeclareNoLinkField(t *testing.T) {
	for _, typ := range []reflect.Type{reflect.TypeFor[Release](), reflect.TypeFor[ReleaseEpisode]()} {
		for f := range typ.Fields() {
			if name := strings.ToLower(f.Name); strings.Contains(name, "download") || strings.Contains(name, "magnet") {
				t.Errorf("%s.%s can hold a download or magnet link", typ.Name(), f.Name)
			}
		}
	}
}

// Sonarr 5 declares parsedInfo, release and decision nullable; a null one reads as
// that part's zero values.
func TestReleaseSearchReadsSonarr5NullParts(t *testing.T) {
	c, f := engineClient(t, engineCases()["Sonarr v5 (API v5)"])
	f.on("GET /api/v5/release", ans(200, v5, `[{"parsedInfo":null,"release":null,"decision":null,"mappedSeriesId":41,"releaseWeight":0},
		{"parsedInfo":{"quality":null},"release":{"guid":"g-9","indexerId":2},"decision":{"approved":true,"rejections":null},"releaseWeight":1}]`))
	got, err := c.EpisodeReleases(t.Context(), 7)
	if err != nil {
		t.Fatalf("EpisodeReleases: %v", err)
	}
	wantReleases(t, got, []Release{{MappedSeriesID: 41}, {GUID: "g-9", IndexerID: 2, Weight: 1, Approved: true}})
}

func TestReleaseSearchRefusesANullItem(t *testing.T) {
	for engineName, tc := range sonarrEngines {
		prefix := tc.prefix
		bodies := map[string]string{
			"a null release":           `[null]`,
			"a null mapped episode":    `[{"mappedEpisodeInfo":[null]}]`,
			"a flag word":              `[{"indexerFlags":"G_Scene"}]`,
			"a negative flag set":      `[{"indexerFlags":-1}]`,
			"a null rejection, Sonarr": `[{"rejections":["a",null]}]`,
		}
		if prefix == sonarrV5Prefix {
			bodies["a flag word"] = `[{"release":{"indexerFlags":"G_Scene"}}]`
			bodies["a negative flag set"] = `[{"release":{"indexerFlags":-1}}]`
			bodies["a null rejection, Sonarr"] = `[{"decision":{"rejections":[{"message":"a"},null]}}]`
		}
		for name, answer := range bodies {
			t.Run(engineName+" "+name, func(t *testing.T) {
				c, f := engineClient(t, engineCases()[engineName])
				f.on("GET "+prefix+"/release", ans(200, tc.version, answer))
				got, err := c.EpisodeReleases(t.Context(), 7)
				if _, ok := errors.AsType[*arrapi.DecodeError](err); !ok || got != nil {
					t.Errorf("EpisodeReleases = (%v, %v), want a *arrapi.DecodeError", got, err)
				}
				if n := count(f, "GET "+prefix+"/release"); n != 1 {
					t.Errorf("sent %d searches, want 1", n)
				}
			})
		}
	}
}

func TestReleaseSearchRefusesBadInputBeforeAnyRequest(t *testing.T) {
	for name, tc := range map[string]struct {
		search func(context.Context, *Client) ([]Release, error)
		want   error
	}{
		"SeasonReleases series id 0": {
			func(ctx context.Context, c *Client) ([]Release, error) {
				return c.SeasonReleases(ctx, SeasonRef{Number: 1})
			},
			errSeriesID,
		},
		"SeasonReleases season -1": {
			func(ctx context.Context, c *Client) ([]Release, error) {
				return c.SeasonReleases(ctx, SeasonRef{SeriesID: 41, Number: -1})
			},
			errSeason,
		},
		"EpisodeReleases id 0": {
			func(ctx context.Context, c *Client) ([]Release, error) { return c.EpisodeReleases(ctx, 0) },
			errEpisodeID,
		},
		"EpisodeReleases id -2": {
			func(ctx context.Context, c *Client) ([]Release, error) { return c.EpisodeReleases(ctx, -2) },
			errEpisodeID,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake().sonarr4(v4)
			got, err := tc.search(t.Context(), newClient(t, f))
			if got != nil || !errors.Is(err, tc.want) {
				t.Errorf("= (%v, %v), want (nil, %v)", got, err, tc.want)
			}
			wantRequests(t, f)
		})
	}
}

func TestGrabSendsTheGUIDAndIndexer(t *testing.T) {
	for engineName, tc := range sonarrEngines {
		prefix := tc.prefix
		t.Run(engineName, func(t *testing.T) {
			f := tc.serve(newFake())
			c := newClient(t, f)
			cached(t, c, f)
			var got string
			f.on("POST "+prefix+"/release", body(&got, ans(200, tc.version, `{"guid":"g-1","indexerId":3}`)))
			if err := c.Grab(t.Context(), "g-1", 3); err != nil {
				t.Fatalf("Grab: %v", err)
			}
			if want := `{"guid":"g-1","indexerId":3}`; got != want {
				t.Errorf("grab body = %s, want %s", got, want)
			}
			wantRequests(t, f, join(tc.detect, []string{"POST " + prefix + "/release"})...)
		})
	}
}

// The refusals Sonarr's ReleaseController writes for a grab (Sonarr.Api.V3 Indexers and
// Sonarr.Api.V5 Release), and whether each is classified.
var grabRefusals = map[string]struct {
	message string
	code    int
	want    arrapi.GrabReason // 0: a plain *arrapi.StatusError
}{
	"the cache miss":            {"Couldn't find requested release in cache, try searching again", 404, arrapi.GrabNotCached},
	"unparsed episodes":         {"Unable to parse episodes in the release, will need to be manually provided", 404, arrapi.GrabUnmapped},
	"no matching series":        {"Unable to find matching series and episodes, will need to be manually provided", 404, arrapi.GrabUnmapped},
	"the indexer failed":        {"Getting release from indexer failed", 409, arrapi.GrabUnavailable},
	"the indexer failed, why":   {"Getting release from indexer failed: Connection refused", 409, arrapi.GrabUnavailable},
	"a proxy's 404":             {"Not Found", 404, 0},
	"a database constraint":     {"UNIQUE constraint failed: History.Id", 409, 0},
	"the cache sentence, a 500": {"Couldn't find requested release in cache, try searching again", 500, 0},
}

func TestGrabRefusalIsClassifiedByTheArrsSentence(t *testing.T) {
	for engineName, tc := range sonarrEngines {
		prefix := tc.prefix
		for name, refusal := range grabRefusals {
			for headerName, header := range map[string]string{"attributed": tc.version, "header-less": ""} {
				t.Run(engineName+" "+name+" "+headerName, func(t *testing.T) {
					f := tc.serve(newFake())
					c := newClient(t, f)
					msg, _ := json.Marshal(map[string]string{"message": refusal.message})
					f.on("POST "+prefix+"/release", ans(refusal.code, header, string(msg)))
					err := c.Grab(t.Context(), "g-1", 3)
					se := wantStatus(t, err, refusal.code)
					if se.Attributed != (header != "") {
						t.Errorf("Attributed = %v with header %q", se.Attributed, header)
					}
					ge, ok := errors.AsType[*arrapi.GrabError](err)
					switch {
					case refusal.want == 0 && ok:
						t.Errorf("err = %v, want a plain *arrapi.StatusError", err)
					case refusal.want != 0 && (!ok || ge.Reason != refusal.want || ge.Err != se):
						t.Errorf("err = %v, want a *arrapi.GrabError with reason %d over the refusal", err, refusal.want)
					}
					if n := count(f, "POST "+prefix+"/release"); n != 1 {
						t.Errorf("sent %d grabs, want 1", n)
					}
				})
			}
		}
	}
}

// Sonarr 5's 409 quotes its download error (Sonarr.Api.V5 ReleaseController), and one
// is TorrentClientBase's magnet parse failure quoting the release's magnet link, which
// can hold a private tracker's passkey.
func TestGrabRefusalMasksAMagnetLink(t *testing.T) {
	const passkey = "PASSKEY0451"
	f := newFake().sonarr5(v5)
	c := newClient(t, f)
	msg := "Getting release from indexer failed: Failed to parse magnetlink for episode 'Show S01E01': " +
		"'magnet:?xt=urn:btih:zz&dn=Frieren Journey's End \"x\"&tr=https%3A%2F%2Ftracker.example%2Fannounce%2F" + passkey + "'"
	answer, _ := json.Marshal(map[string]string{"message": msg, "description": "NzbDrone.Core.Exceptions.NzbDroneClientException: " + msg + "\n   at Sonarr.Api.V5.Release.ReleaseController.Create()"})
	f.on("POST "+sonarrV5Prefix+"/release", ans(409, v5, string(answer)))
	err := c.Grab(t.Context(), "g-1", 3)
	se := wantStatus(t, err, 409)
	for name, text := range map[string]string{"Error()": err.Error(), "Message": se.Message, "Body": se.Body} {
		if strings.Contains(text, passkey) {
			t.Errorf("%s = %q, holds the passkey", name, text)
		}
	}
	if ge, ok := errors.AsType[*arrapi.GrabError](err); !ok || ge.Reason != arrapi.GrabUnavailable {
		t.Errorf("err = %v, want a *arrapi.GrabError with reason GrabUnavailable", err)
	}
}

// grabCase is one refused grab: the client's key, the answer, and what the error must
// show. A refusal is classified from its raw sentence within the raw budget, whatever
// the key or the display cut, and masked from its first magnet link on the raw text.
type grabCase struct {
	key, body, message string // message "-" is any presented Message
	code               int
	want               arrapi.GrabReason
	banned             []string
}

const grabPasskey = "PASSKEY0451"

// padded is a refusal body of exactly n bytes: msg, then a description of filler.
func padded(msg string, n int) string {
	head := `{"message":"` + msg + `","description":"`
	return head + strings.Repeat("y", n-len(head)-2) + `"}`
}

func grabCases() map[string]grabCase {
	const (
		cacheMiss = "Couldn't find requested release in cache, try searching again"
		indexer   = "Getting release from indexer failed"
		generated = "k3y-9f2e"
	)
	link := "magnet:?xt=urn:btih:zz&tr=https%3A%2F%2Ftracker.example%2Fannounce%2F" + grabPasskey
	quoted := indexer + ": Failed to parse magnetlink for episode 'Show S01E01': '"
	long := "Unable to " + strings.Repeat("map ", 150) + "the release, will need to be manually provided"
	bare := `{"message":"` + cacheMiss + `"}`
	return map[string]grabCase{
		"a key that is a word of the cache miss": {
			key: "cache", code: 404, body: `{"message":"` + cacheMiss + `"}`, want: arrapi.GrabNotCached,
			message: "Couldn't find requested release in [redacted], try searching again",
		},
		"a key that is a word of the indexer failure": {
			key: "indexer", code: 409, body: `{"message":"` + indexer + `"}`, want: arrapi.GrabUnavailable,
			message: "Getting release from [redacted] failed",
		},
		"a short key whose redaction grows the body past the display cap": {
			key: "x", code: 404, body: `{"message":"` + cacheMiss + `","description":"` + strings.Repeat("x ", 7000) + `"}`,
			want: arrapi.GrabNotCached, message: "",
		},
		"a raw body at the raw budget":          {key: generated, code: 404, body: padded(cacheMiss, 64<<10), want: arrapi.GrabNotCached, message: "-"},
		"a raw body one byte over the budget":   {key: generated, code: 404, body: padded(cacheMiss, 64<<10+1), message: ""},
		"a raw body over the budget by padding": {key: generated, code: 404, body: bare + strings.Repeat(" ", 64<<10+4-len(bare)), message: ""},
		"a link in a body over the budget": {
			key: generated, code: 409, body: `{"message":"` + quoted + link + strings.Repeat("x", 64<<10) + `'"}`, message: "-", banned: []string{grabPasskey, "xt=urn"},
		},
		"a link across the budget": {
			key: generated, code: 409, body: `{"message":"` + strings.Repeat("x", 64<<10-40) + link + `'"}`, message: "-", banned: []string{grabPasskey, "xt=urn"},
		},
		"an unmapped refusal past the msg cap": {key: generated, code: 404, body: `{"message":"` + long + `"}`, want: arrapi.GrabUnmapped, message: "-"},
		"a key that is the scheme": {
			key: "magnet", code: 409, body: `{"message":"` + quoted + link + `'"}`, want: arrapi.GrabUnavailable,
			message: "-", banned: []string{grabPasskey, "xt=urn"},
		},
		"a key the scheme ends inside": {
			key: "premagnet", code: 409, body: `{"message":"` + indexer + `: premagnet:?tr=` + grabPasskey + `"}`, want: arrapi.GrabUnavailable,
			message: indexer + ": [***]", banned: []string{grabPasskey, "pre[", "pre"},
		},
		"the scheme escaped in the body": {
			key: generated, code: 409, body: `{"message":"` + quoted + `\u006dagnet\u003a?tr=` + grabPasskey + `'"}`, want: arrapi.GrabUnavailable,
			message: quoted + "[***]", banned: []string{grabPasskey},
		},
		"an escaped backslash before u006d": {
			key: generated, code: 409, body: `{"message":"` + indexer + `: \\u006dagnet:?tr=x then magnet:?tr=` + grabPasskey + `"}`,
			want: arrapi.GrabUnavailable, message: indexer + `: \u006dagnet:?tr=x then [***]`, banned: []string{grabPasskey},
		},
	}
}

func TestGrabDecidesOnTheRawAnswer(t *testing.T) {
	for engineName, eng := range sonarrEngines {
		for name, tc := range grabCases() {
			t.Run(engineName+" "+name, func(t *testing.T) {
				f := eng.serve(newFake())
				c := newClientKey(t, f, masked.NewSecret(tc.key))
				f.on("POST "+eng.prefix+"/release", ans(tc.code, eng.version, tc.body))
				err := c.Grab(t.Context(), "g-1", 3)
				se := wantStatus(t, err, tc.code)
				ge, ok := errors.AsType[*arrapi.GrabError](err)
				switch {
				case tc.want == 0 && ok:
					t.Errorf("err = %v, want a plain *arrapi.StatusError", err)
				case tc.want != 0 && (!ok || ge.Reason != tc.want || ge.Err != se):
					t.Errorf("err = %v, want a *arrapi.GrabError with reason %d over the refusal", err, tc.want)
				}
				if tc.message != "-" && se.Message != tc.message {
					t.Errorf("Message = %q, want %q", se.Message, tc.message)
				}
				// Error renders arrapi's own words, which a key that is a word of them
				// spells; Message and Body are the server's text.
				for _, text := range []string{err.Error(), se.Message, se.Body} {
					for _, banned := range tc.banned {
						if strings.Contains(text, banned) {
							t.Errorf("%.120q holds %q", text, banned)
						}
					}
				}
				for _, text := range []string{se.Message, se.Body} {
					if strings.Contains(text, tc.key) {
						t.Errorf("%.120q holds the key", text)
					}
				}
			})
		}
	}
}

// A grab answered by another server version is masked in both representations and
// never classified, and its Status stays the concrete *arrapi.StatusError.
func TestGrabRefusalFromAnotherVersionIsMasked(t *testing.T) {
	f := newFake().sonarr5(v5)
	c := newClient(t, f)
	msg := "Getting release from indexer failed: 'magnet:?tr=" + grabPasskey + "'"
	f.on("POST "+sonarrV5Prefix+"/release", ans(409, "5.0.0.9999", `{"message":"Getting release from indexer failed: \u0027\u006dagnet:?tr=`+grabPasskey+`\u0027","title":"`+msg+`"}`))
	err := c.Grab(t.Context(), "g-1", 3)
	e := wantChanged(t, err)
	if e.Status == nil || e.Status.Code != 409 {
		t.Fatalf("Status = %#v, want the concrete 409", e.Status)
	}
	if _, ok := errors.AsType[*arrapi.GrabError](err); ok {
		t.Errorf("err = %v, want no *arrapi.GrabError", err)
	}
	for _, text := range []string{err.Error(), e.Status.Message, e.Status.Body} {
		if strings.Contains(text, grabPasskey) {
			t.Errorf("%q holds the passkey", text)
		}
	}
}

// A refusal from another server version came from a server the grab was not sent to
// as detected, so its sentence is not read.
func TestGrabRefusalFromAnotherVersionIsNotClassified(t *testing.T) {
	f := newFake().sonarr4(v4)
	c := newClient(t, f)
	f.on("POST /api/v3/release", ans(404, v5, `{"message":"Couldn't find requested release in cache, try searching again"}`))
	err := c.Grab(t.Context(), "g-1", 3)
	wantChanged(t, err)
	if _, ok := errors.AsType[*arrapi.GrabError](err); ok {
		t.Errorf("err = %v, want no *arrapi.GrabError", err)
	}
}

func TestGrabRefusesBadInputBeforeAnyRequest(t *testing.T) {
	for name, tc := range map[string]struct {
		guid    string
		indexer int
		want    error
	}{
		"an empty guid": {"", 3, errGrabGUID},
		"indexer id 0":  {"g-1", 0, errGrabIndexer},
		"indexer id -1": {"g-1", -1, errGrabIndexer},
		"both missing":  {"", 0, errGrabGUID},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake().sonarr4(v4)
			if err := newClient(t, f).Grab(t.Context(), tc.guid, tc.indexer); !errors.Is(err, tc.want) {
				t.Errorf("Grab = %v, want %v", err, tc.want)
			}
			wantRequests(t, f)
		})
	}
}

// The lowest id or limit each method takes passes its input check and is sent.
func TestLowestValidInputIsSent(t *testing.T) {
	for name, call := range map[string]func(*Client) error{
		"MediaCover": func(c *Client) error {
			_, _, err := c.MediaCover(t.Context(), 1, "poster.jpg", 1)
			return err
		},
		"SeasonReleases":  func(c *Client) error { _, err := c.SeasonReleases(t.Context(), SeasonRef{SeriesID: 1}); return err },
		"EpisodeReleases": func(c *Client) error { _, err := c.EpisodeReleases(t.Context(), 1); return err },
		"Grab":            func(c *Client) error { return c.Grab(t.Context(), "g-1", 1) },
		"SeriesSearch":    func(c *Client) error { _, err := c.SeriesSearch(t.Context(), 1); return err },
		"EpisodeSearch":   func(c *Client) error { _, err := c.EpisodeSearch(t.Context(), []int{1}); return err },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake().sonarr4(v4)
			err := call(newClient(t, f))
			for _, refusal := range []error{errSeriesID, errMediaCoverLimit, errEpisodeID, errGrabIndexer, errSearchEpisodes} {
				if errors.Is(err, refusal) {
					t.Fatalf("%s refused its lowest valid input: %v", name, err)
				}
			}
			if len(f.requests()) == 0 {
				t.Errorf("%s sent nothing", name)
			}
		})
	}
}
