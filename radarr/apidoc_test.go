package radarr

import (
	"os/exec"
	"strings"
	"testing"
)

// goDoc returns `go doc <symbol>` run in this package, every run of whitespace one
// space, since go doc re-wraps a doc comment's paragraphs.
func goDoc(t *testing.T, symbol string) string {
	t.Helper()
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Fatalf("the go command is needed to read the API text: %v", err)
	}
	out, err := exec.CommandContext(t.Context(), gobin, "doc", symbol).CombinedOutput()
	if err != nil {
		t.Fatalf("go doc %s: %v\n%s", symbol, err, out)
	}
	return strings.Join(strings.Fields(string(out)), " ")
}

// TestHistorySinceDocNamesTheInnerJoin pins the public text callers rely on: Radarr's
// /history/since inner-joins each record with its movie, oldest first.
func TestHistorySinceDocNamesTheInnerJoin(t *testing.T) {
	doc := goDoc(t, "Client.HistorySince")
	for _, want := range []string{"inner-joins each record with its movie", "oldest first"} {
		if !strings.Contains(doc, want) {
			t.Errorf("go doc Client.HistorySince lacks %q:\n%s", want, doc)
		}
	}
}

// TestHistoryForMovieDocNamesTheOrderAndTheJoin pins the public text callers rely on:
// Radarr's GetByMovieId inner-joins each record with its movie, newest first
// (NzbDrone.Core/History/HistoryRepository.cs GetByMovieId), and the route does not page.
func TestHistoryForMovieDocNamesTheOrderAndTheJoin(t *testing.T) {
	doc := goDoc(t, "Client.HistoryForMovie")
	for _, want := range []string{"newest first", "inner-joins each record with its movie", "no records and no error", "does not page"} {
		if !strings.Contains(doc, want) {
			t.Errorf("go doc Client.HistoryForMovie lacks %q:\n%s", want, doc)
		}
	}
}

// TestInstanceNameDocWarnsItIsNoIdentity pins the warning callers rely on: the name is
// user-set and defaults to the application's, so two servers can share it.
func TestInstanceNameDocWarnsItIsNoIdentity(t *testing.T) {
	doc := goDoc(t, "Info.InstanceName")
	for _, want := range []string{"label the user sets", "not unique", "never identifies a server"} {
		if !strings.Contains(doc, want) {
			t.Errorf("go doc Info.InstanceName lacks %q:\n%s", want, doc)
		}
	}
}
