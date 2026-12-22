package main

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/forgeapi/v3"
	"github.com/cplieger/forgeapi/v3/github/githubtest"
)

// fakeBranches are the branches the tests' manifests and episode sets name.
var fakeBranches = []string{"develop", "main", "master"}

// fakeCommit is one commit a fake GitHub serves: its id, the branches at it
// and its files by path.
type fakeCommit struct {
	files    map[string]string
	sha      string
	branches []string
}

// fakeGitHub is a fake github.com serving each public repository's commits,
// by "owner/name", for the reads the tool sends through forgeapi. The raw
// files stay on each test's own raw server.
func fakeGitHub(t *testing.T, commits map[string][]fakeCommit) *githubtest.Fake {
	t.Helper()
	gh := githubtest.New(t, forgeapi.ProductGitHubCom)
	for i, repo := range slices.Sorted(maps.Keys(commits)) {
		owner, name, _ := strings.Cut(repo, "/")
		id := int64(i + 1)
		gh.AddRepo(&githubtest.Repo{ID: id, Name: name, DefaultBranch: "main", Owner: forgeapi.Owner{ForgeID: id, Login: owner, Kind: forgeapi.OwnerOrg}})
		for _, c := range commits[repo] {
			files := map[string]githubtest.File{}
			for p, body := range c.files {
				files[p] = githubtest.File{Content: []byte(body)}
			}
			gh.Commits.Add(repo, &githubtest.Commit{SHA: c.sha, Branches: c.branches, Files: files})
		}
	}
	return gh
}

func gitHubOn(gh *githubtest.Fake) openForge {
	_, reach := gh.Connection()
	return gitHub(reach...)
}

func clientOn(t *testing.T, gh *githubtest.Fake, token string) *forgeapi.Client {
	t.Helper()
	c, err := gitHubOn(gh)(t.Context(), token)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

// TestEntriesListsEveryRegularFileOnce: a listing reads every page of the
// directory, keeps its regular files alone and is read once per run; the
// root lists as path.Dir names it.
func TestEntriesListsEveryRegularFileOnce(t *testing.T) {
	gh := fakeGitHub(t, map[string][]fakeCommit{trashRepo: nil})
	files := map[string]githubtest.File{
		"cf/nested.json/a.json": {Content: []byte("{}")},
		"cf/link.json":          {Mode: "120000", Content: []byte("000.json")},
		"top.json":              {Content: []byte("{}")},
	}
	var want []string
	for i := range forgeapi.DefaultPageBound + 1 {
		p := fmt.Sprintf("cf/%03d.json", i)
		files[p] = githubtest.File{Content: []byte("{}")}
		want = append(want, p)
	}
	gh.Commits.Add(trashRepo, &githubtest.Commit{SHA: commitH, Files: files})
	up := newUpstream("http://raw.invalid", clientOn(t, gh, ""))
	got, err := up.dir(t.Context(), trashRepo, commitH, "cf")
	if slices.Sort(got); err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %d files %v, %v; want the %d regular files", len(got), got, err, len(want))
	}
	sent := len(gh.Requests())
	again, err := up.dir(t.Context(), trashRepo, commitH, "cf")
	if slices.Sort(again); err != nil || !slices.Equal(again, want) || len(gh.Requests()) != sent {
		t.Errorf("second listing: %d files, %v, %d more requests; want the same files and no request", len(again), err, len(gh.Requests())-sent)
	}
	if root, err := up.dir(t.Context(), trashRepo, commitH, "."); err != nil || !slices.Equal(root, []string{"top.json"}) {
		t.Errorf("root listing %v, %v; want top.json", root, err)
	}
}

// TestHeadIsGoneOnlyWhenTheRefIs: only a ref the repository does not hold
// reads as a gone branch; a ref whose commit the forge then cannot find and a
// name the forge refuses as a ref are failed reads.
func TestHeadIsGoneOnlyWhenTheRefIs(t *testing.T) {
	gh := fakeGitHub(t, map[string][]fakeCommit{sonarrRp: {{sha: commitH, branches: []string{"develop"}}}})
	gh.Answer("GET /repos/"+sonarrRp+"/git/commits/"+commitH, 404, nil, `{"message":"Not Found","status":"404"}`)
	up := newUpstream("http://raw.invalid", clientOn(t, gh, ""))
	for _, tc := range []struct {
		name, branch string
		gone         bool
	}{
		{"the commit read answers 404", "develop", false},
		{"the repository lacks the branch", "main", true},
		{"refused as a ref before any request", "bad name", false},
	} {
		if head, err := up.head(t.Context(), sonarrRp, tc.branch); err == nil || errors.Is(err, errNotFound) != tc.gone {
			t.Errorf("%s: got %s, %v; want an error, errNotFound %t", tc.name, head, err, tc.gone)
		}
	}
}
