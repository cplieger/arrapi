package radarr

import (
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

var contract = specdrift.Contract{
	Name:   "Radarr (API v3)",
	Repo:   "Radarr/Radarr",
	Branch: "develop",
	Path:   "src/Radarr.Api.V3/openapi.json",
	Mirror: "radarr-api-v3-openapi.json",
}

func TestUpstreamSchemaDrift(t *testing.T) {
	doc := specdrift.Load(t, &contract)
	for schema, rows := range map[string][]reflect.Type{
		"SystemResource":     {reflect.TypeFor[arr.Status]()},
		"MovieResource":      {reflect.TypeFor[movieRow]()},
		"HistoryResource":    {reflect.TypeFor[historyRow]()},
		"QueueResource":      {reflect.TypeFor[queueRow]()},
		"TagResource":        {reflect.TypeFor[arr.TagRow]()},
		"RootFolderResource": {reflect.TypeFor[arr.RootFolderRow]()},
		"CommandResource":    {reflect.TypeFor[arr.CommandAnswer]()},
		"ReleaseResource":    {reflect.TypeFor[releaseRow](), reflect.TypeFor[arr.GrabRow]()},
	} {
		for _, row := range rows {
			for _, p := range doc.CheckDTO(schema, row, specdrift.Kinds{reflect.TypeFor[arr.Word](): "string"}) {
				t.Error(p)
			}
		}
	}
}

// TestUpstreamRequestDrift makes every call and looks up in the document what it sent.
func TestUpstreamRequestDrift(t *testing.T) {
	doc := specdrift.Load(t, &contract)
	c, s := start(t)
	s.Any(arrtest.OK("[]"))
	ctx := t.Context()
	calls := []error{
		second(c.Movies(ctx)), second(c.HistorySince(ctx, time.Unix(0, 0))), second(c.HistoryForMovie(ctx, 1)),
		second(c.Queue(ctx)), second(c.Tags(ctx)), second(c.RootFolders(ctx)), second(c.MovieReleases(ctx, 1)),
	}
	for i, err := range calls {
		if err != nil {
			t.Errorf("call %d: %v", i, err)
		}
	}
	// These want no list, so they fail here after they were sent.
	_, _, _ = c.MovieByID(ctx, 1)
	_, _, _ = c.Poster(ctx, 1)
	_ = c.RescanMovie(ctx, 1)
	_ = c.Grab(ctx, "g-1", 1)
	sent := slices.Compact(slices.Sorted(slices.Values(s.Sent())))
	if len(sent) != len(calls)+5 { // and the question who answers
		t.Fatalf("sent %q", sent)
	}
	for _, r := range sent {
		method, uri, _ := strings.Cut(r, " ")
		for _, p := range doc.CheckRequest(method, uri) {
			t.Error(p)
		}
	}
}

func second[T any](_ T, err error) error { return err }

func TestUpstreamEvents(t *testing.T) {
	words, err := specdrift.Load(t, &contract).PropertyEnum("HistoryResource", "eventType")
	if err != nil {
		t.Fatal(err)
	}
	for e, word := range eventWords {
		if word != "" && !slices.Contains(words, string(word)) {
			t.Errorf("event %d is no longer %q: %v", e, word, words)
		}
	}
}

// TestMirrorWorkflowMirrorsContract: the workflow refreshes the copy of this document
// that a test run falls back to.
func TestMirrorWorkflowMirrorsContract(t *testing.T) {
	workflow, err := os.ReadFile("../.github/workflows/schema-mirror.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range specdrift.CheckMirrored(string(workflow), &contract) {
		t.Error(p)
	}
}
