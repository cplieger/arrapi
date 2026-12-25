package main

import (
	"crypto/sha1" // git names a file's content by SHA-1
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"
)

// fakeBranches are the branches the tests' manifests name.
var fakeBranches = []string{"develop", "main", "master"}

// fakeCommit is one commit a fake GitHub serves: its id, the branches at it
// and its files by path; links are the paths that are symbolic links.
type fakeCommit struct {
	files    map[string]string
	links    map[string]bool
	sha      string
	branches []string
}

// fakeHub answers the reads gitHub sends, for each public repository's
// commits by "owner/name". The raw files stay on each test's own raw server.
type fakeHub struct {
	commits map[string][]fakeCommit
	url     string
	auth    []string // the Authorization of each request, in order
	mu      sync.Mutex
}

func fakeGitHub(t *testing.T, commits map[string][]fakeCommit) *fakeHub {
	t.Helper()
	h := &fakeHub{commits: commits}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/{owner}/{repo}/git/ref/heads/{branch...}", h.answer(readBranch))
	mux.HandleFunc("GET /repos/{owner}/{repo}/contents/{dir...}", h.answer(listFiles))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	h.url = srv.URL
	return h
}

// answer serves what read returns of a known repository, else GitHub's 404.
func (h *fakeHub) answer(read func([]fakeCommit, *http.Request) any) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		h.auth = append(h.auth, r.Header.Get("Authorization"))
		commits, ok := h.commits[r.PathValue("owner")+"/"+r.PathValue("repo")]
		h.mu.Unlock()
		var body any
		if ok {
			body = read(commits, r)
		}
		if body == nil {
			w.WriteHeader(http.StatusNotFound)
			body = map[string]string{"message": "Not Found"}
		}
		_ = json.NewEncoder(w).Encode(body)
	}
}

func readBranch(commits []fakeCommit, r *http.Request) any {
	for i := range commits {
		if slices.Contains(commits[i].branches, r.PathValue("branch")) {
			return map[string]any{"object": map[string]string{"type": "commit", "sha": commits[i].sha}}
		}
	}
	return nil
}

// listFiles lists a directory as GitHub does, cut at 1,000 entries.
func listFiles(commits []fakeCommit, r *http.Request) any {
	i := slices.IndexFunc(commits, func(c fakeCommit) bool { return c.sha == r.URL.Query().Get("ref") })
	if i < 0 {
		return nil
	}
	dir := path.Clean("/" + r.PathValue("dir"))
	kinds := map[string]map[string]string{}
	for p, body := range commits[i].files {
		rest, ok := strings.CutPrefix("/"+p, strings.TrimSuffix(dir, "/")+"/")
		if !ok {
			continue
		}
		name, _, nested := strings.Cut(rest, "/")
		sum := sha1.Sum(fmt.Appendf(nil, "blob %d\x00%s", len(body), body))
		e := map[string]string{"type": "file", "path": strings.TrimPrefix(path.Join(dir, name), "/"), "sha": hex.EncodeToString(sum[:])}
		switch {
		case nested:
			e["type"] = "dir"
		case commits[i].links[p]:
			e["type"] = "symlink"
		}
		kinds[name] = e
	}
	if len(kinds) == 0 {
		return nil
	}
	entries := []map[string]string{}
	for _, e := range kinds {
		entries = append(entries, e)
	}
	return entries[:min(len(entries), maxDirEntries)]
}

// sent returns the Authorization of every request so far.
func (h *fakeHub) sent() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.auth)
}

func (h *fakeHub) client(token string) *gitHub { return newGitHub(h.url, token) }

// TestEntriesListsEveryRegularFileOnce: a listing keeps a directory's regular
// files alone and is read once per run; the root lists as path.Dir names it.
func TestEntriesListsEveryRegularFileOnce(t *testing.T) {
	files := map[string]string{"cf/nested.json/a.json": "{}", "cf/link.json": "000.json", "top.json": "{}"}
	var want []string
	for i := range maxDirEntries - 3 {
		p := fmt.Sprintf("cf/%03d.json", i)
		files[p] = "{}"
		want = append(want, p)
	}
	slices.Sort(want)
	hub := fakeGitHub(t, map[string][]fakeCommit{trashRepo: {{sha: commitH, files: files, links: map[string]bool{"cf/link.json": true}}}})
	up := newUpstream("http://raw.invalid", hub.client(""))
	got, err := up.dir(t.Context(), trashRepo, commitH, "cf")
	if slices.Sort(got); err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %d files %v, %v; want the %d regular files", len(got), got, err, len(want))
	}
	sent := len(hub.sent())
	again, err := up.dir(t.Context(), trashRepo, commitH, "cf")
	if slices.Sort(again); err != nil || !slices.Equal(again, want) || len(hub.sent()) != sent {
		t.Errorf("second listing: %d files, %v, %d more requests; want the same files and no request", len(again), err, len(hub.sent())-sent)
	}
	if root, err := up.dir(t.Context(), trashRepo, commitH, "."); err != nil || !slices.Equal(root, []string{"top.json"}) {
		t.Errorf("root listing %v, %v; want top.json", root, err)
	}
}

// TestEntriesRefusesACutListing: GitHub ends a listing at 1,000 entries and
// does not say so.
func TestEntriesRefusesACutListing(t *testing.T) {
	files := map[string]string{}
	for i := range maxDirEntries + 1 {
		files[fmt.Sprintf("cf/%04d.json", i)] = "{}"
	}
	hub := fakeGitHub(t, map[string][]fakeCommit{trashRepo: {{sha: commitH, files: files}}})
	if got, err := newUpstream("http://raw.invalid", hub.client("")).dir(t.Context(), trashRepo, commitH, "cf"); err == nil {
		t.Errorf("listed %d files, want an error", len(got))
	}
}

func TestEntriesRefusesANullListing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("null")) }))
	t.Cleanup(srv.Close)
	if got, err := newGitHub(srv.URL, "").files(t.Context(), trashRepo, commitH, "cf"); err == nil {
		t.Errorf("listed %v, want an error", got)
	}
}

// TestTokenStaysOnTheAPI: a redirect within the API is followed, as a renamed
// repository's is, and one to another host gets no request.
func TestTokenStaysOnTheAPI(t *testing.T) {
	hub := fakeGitHub(t, map[string][]fakeCommit{sonarrRp: {{sha: commitH, branches: []string{"develop"}}}})
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the other host got a request") }))
	t.Cleanup(other.Close)
	target := ""
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/Old/Name/git/ref/heads/{branch...}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target+strings.Replace(r.URL.Path, "Old/Name", sonarrRp, 1), http.StatusMovedPermanently)
	})
	mux.HandleFunc("GET /repos/{owner}/{repo}/git/ref/heads/{branch...}", hub.answer(readBranch))
	api := httptest.NewServer(mux)
	t.Cleanup(api.Close)
	g := newGitHub(api.URL, "s3cret")
	if sha, err := g.branch(t.Context(), "Old/Name", "develop"); err != nil || sha != commitH {
		t.Errorf("renamed repository: %s, %v; want %s", sha, err, commitH)
	}
	target = other.URL
	if sha, err := g.branch(t.Context(), "Old/Name", "develop"); err == nil {
		t.Errorf("redirect to another host: %s, want an error", sha)
	}
}

func TestHeadResolvesOncePerRun(t *testing.T) {
	hub := fakeGitHub(t, map[string][]fakeCommit{sonarrRp: {
		{sha: commitH, branches: []string{"develop"}},
		{sha: recordedP, branches: []string{"main"}},
	}})
	up := newUpstream("http://raw.invalid", hub.client(""))
	first, err := up.head(t.Context(), sonarrRp, "develop")
	if err != nil || first != commitH {
		t.Fatalf("first read %s, %v; want %s", first, err, commitH)
	}
	const movedTo = "2222222222222222222222222222222222222222"
	hub.mu.Lock()
	hub.commits[sonarrRp] = []fakeCommit{{sha: movedTo, branches: []string{"develop"}}, {sha: recordedP, branches: []string{"main"}}}
	hub.mu.Unlock()
	sent := len(hub.sent())
	again, err := up.head(t.Context(), sonarrRp, "develop")
	if err != nil || again != first || len(hub.sent()) != sent {
		t.Errorf("second read after a push %s, %v, %d requests; want %s and none", again, err, len(hub.sent())-sent, first)
	}
	if other, err := up.head(t.Context(), sonarrRp, "main"); err != nil || other != recordedP {
		t.Errorf("another branch %s, %v; want %s", other, err, recordedP)
	}
}

func TestHeadReadsOneBranch(t *testing.T) {
	hub := fakeGitHub(t, map[string][]fakeCommit{sonarrRp: {{sha: commitH, branches: []string{"develop", "feat/v5"}}}})
	up := newUpstream("http://raw.invalid", hub.client(""))
	for _, branch := range []string{"main", "feat"} {
		if head, err := up.head(t.Context(), sonarrRp, branch); !errors.Is(err, errNotFound) {
			t.Errorf("a branch the repository lacks, %s: %s, %v; want not found", branch, head, err)
		}
	}
	if head, err := up.head(t.Context(), sonarrRp, "feat/v5"); err != nil || head != commitH {
		t.Errorf("a branch with a slash: %s, %v; want %s", head, err, commitH)
	}
}

func TestNamesThatReachAURL(t *testing.T) {
	for _, tc := range []struct {
		check func(string) error
		good  []string
		bad   []string
	}{
		{checkRepo, []string{"Sonarr/Sonarr", "a-b/c.d_e"}, []string{"", "a", "a/", "/a", "a/b/c", "../..", "a/.", "a/..", "a b/c", "a/b?c"}},
		{checkBranch, []string{"main", "feat/v5", "v5-develop"}, []string{"", ".", "../x", "a//b", "/a", "a/", "bad name", "a?b", "a%2fb", "a#b"}},
	} {
		for _, s := range tc.good {
			if err := tc.check(s); err != nil {
				t.Errorf("%q: %v, want it accepted", s, err)
			}
		}
		for _, s := range tc.bad {
			if tc.check(s) == nil {
				t.Errorf("%q accepted", s)
			}
		}
	}
}
