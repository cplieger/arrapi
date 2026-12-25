package sonarr

import (
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/arrapi/v4/internal/arr"
	"github.com/cplieger/arrapi/v4/internal/arrtest"
	"github.com/cplieger/arrapi/v4/internal/specdrift"
)

var (
	contractV4 = specdrift.Contract{
		Name: "Sonarr v4 (API v3)",
		Repo: "Sonarr/Sonarr",
		// v4-develop, not develop: develop's Sonarr.Api.V3 is Sonarr 5's deprecated view.
		Branch: "v4-develop",
		Path:   "src/Sonarr.Api.V3/openapi.json",
		Mirror: "sonarr-v4-api-v3-openapi.json",
	}
	contractV5 = specdrift.Contract{
		Name:   "Sonarr v5 (API v5)",
		Repo:   "Sonarr/Sonarr",
		Branch: "develop",
		Path:   "src/Sonarr.Api.V5/openapi.json",
		Mirror: "sonarr-v5-api-v5-openapi.json",
	}
)

type row struct {
	typ    reflect.Type
	schema string
}

// document is one version's document, the rows read by it, and the names of those rows
// it does not have, which its server therefore does not send.
type document struct {
	contract specdrift.Contract
	version  version
	rows     []row
	others   []string
}

func documents() []document {
	alike := []row{
		{reflect.TypeFor[arr.Status](), "SystemResource"},
		{reflect.TypeFor[seriesRow](), "SeriesResource"},
		{reflect.TypeFor[episodeRow](), "EpisodeResource"},
		{reflect.TypeFor[fileRow](), "EpisodeFileResource"},
		{reflect.TypeFor[historyRow](), "HistoryResource"},
		{reflect.TypeFor[queueRow](), "QueueResource"},
		{reflect.TypeFor[arr.TagRow](), "TagResource"},
		{reflect.TypeFor[arr.RootFolderRow](), "RootFolderResource"},
		{reflect.TypeFor[arr.CommandAnswer](), "CommandResource"},
	}
	return []document{
		{
			contract: contractV4, version: four,
			rows: append(slices.Clone(alike), row{reflect.TypeFor[releaseRowV4](), "ReleaseResource"}, row{reflect.TypeFor[arr.GrabRow](), "ReleaseResource"}),
			// seasonType is what an updated server is known by: TestSonarr5OverTheOldAPI.
			others: []string{
				"SeriesResource.seasonType", "SeriesResource.seasonTypes", "SeriesResource.language", "SeriesResource.originalTitle",
				"SeriesResource.translations", "SeriesResource.aniListIds", "MediaInfoResource.audioStreams", "QueueResource.episodeIds",
			},
		},
		{
			contract: contractV5, version: five,
			rows:   append(slices.Clone(alike), row{reflect.TypeFor[releaseRowV5](), "ReleaseResource"}, row{reflect.TypeFor[arr.GrabRow](), "ReleaseGrabResource"}),
			others: []string{"MediaInfoResource.audioLanguages", "QueueResource.episodeId"},
		},
	}
}

func TestUpstreamSchemaDrift(t *testing.T) {
	for _, d := range documents() {
		t.Run(d.contract.Name, func(t *testing.T) {
			doc := specdrift.Load(t, &d.contract)
			for _, r := range d.rows {
				for _, p := range doc.CheckDTO(r.schema, r.typ, specdrift.Kinds{reflect.TypeFor[arr.Word](): "string"}, d.others...) {
					t.Error(p)
				}
			}
		})
	}
}

// TestUpstreamRequestDrift makes every call and looks up in the document what it sent.
func TestUpstreamRequestDrift(t *testing.T) {
	for _, d := range documents() {
		t.Run(d.contract.Name, func(t *testing.T) {
			doc := specdrift.Load(t, &d.contract)
			c, s := start(t, d.version)
			s.Any(arrtest.OK("[]"))
			ctx := t.Context()
			calls := []error{
				second(c.Series(ctx)), second(c.Episodes(ctx, 1)), second(c.EpisodesWithFiles(ctx, 1)), second(c.EpisodeFiles(ctx, 1)),
				second(c.HistorySince(ctx, time.Unix(0, 0))), second(c.HistoryForSeries(ctx, 1)), second(c.Queue(ctx)), second(c.Tags(ctx)),
				second(c.RootFolders(ctx)), second(c.SeasonReleases(ctx, 1, 1)), second(c.EpisodeReleases(ctx, 1)),
			}
			for i, err := range calls {
				if err != nil {
					t.Errorf("call %d: %v", i, err)
				}
			}
			// These want no list, so they fail here after they were sent.
			_, _, _ = c.SeriesByID(ctx, 1)
			_, _, _ = c.Poster(ctx, 1)
			_ = c.RescanSeries(ctx, 1)
			_ = c.Grab(ctx, "g-1", 1)
			sent := slices.Compact(slices.Sorted(slices.Values(s.Sent())))
			routes := slices.DeleteFunc(slices.Clone(sent), func(r string) bool { return strings.HasSuffix(r, "/system/status") })
			if len(routes) != len(calls)+4 {
				t.Fatalf("%d routes for %d calls: %q", len(routes), len(calls)+4, routes)
			}
			for _, r := range sent {
				method, uri, _ := strings.Cut(r, " ")
				if d.version == four && strings.HasPrefix(uri, "/api/v5/") {
					continue // the question whether it is Sonarr 5
				}
				for _, p := range doc.CheckRequest(method, uri) {
					t.Error(p)
				}
			}
		})
	}
}

func second[T any](_ T, err error) error { return err }

func TestUpstreamEvents(t *testing.T) {
	for _, d := range documents() {
		words, err := specdrift.Load(t, &d.contract).PropertyEnum("HistoryResource", "eventType")
		if err != nil {
			t.Fatal(err)
		}
		for e, word := range eventWords {
			if word != "" && !slices.Contains(words, string(word)) {
				t.Errorf("%s: event %d is no longer %q: %v", d.contract.Name, e, word, words)
			}
		}
	}
}

// TestTheDocumentsAreTheRightOnes: Sonarr's branch develop holds an API v3 too, that of
// Sonarr 5, which numbers series in their own order.
func TestTheDocumentsAreTheRightOnes(t *testing.T) {
	if contractV4.Branch != "v4-develop" || contractV5.Branch != "develop" {
		t.Errorf("branches %q and %q", contractV4.Branch, contractV5.Branch)
	}
	if text := specdrift.Load(t, &contractV5).Description(); !strings.Contains(text, "Sonarr v5") {
		t.Errorf("the description %q does not name Sonarr v5", text)
	}
	// Sonarr 5 ignores Sonarr 4's name for the wish to have the files, and sends none.
	params, err := specdrift.Load(t, &contractV5).QueryParams(http.MethodGet, "/api/v5/episode")
	if err != nil || params["includeEpisodeFile"] || !params["includeSubresources"] {
		t.Errorf("the names for /api/v5/episode are %v, %v", params, err)
	}
}

// TestMirrorWorkflowMirrorsContract: the workflow refreshes the copies of these
// documents that a test run falls back to.
func TestMirrorWorkflowMirrorsContract(t *testing.T) {
	workflow, err := os.ReadFile("../.github/workflows/schema-mirror.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range specdrift.CheckMirrored(string(workflow), &contractV4, &contractV5) {
		t.Error(p)
	}
}
