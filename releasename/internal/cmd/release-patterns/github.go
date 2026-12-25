package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/cplieger/go/masked"
)

const (
	gitHubAPI = "https://api.github.com"
	// maxDirEntries is the most entries GitHub lists of a directory; it does
	// not say when it left some out.
	maxDirEntries = 1000
)

var (
	repoRE   = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)
	branchRE = regexp.MustCompile(`^[A-Za-z0-9._/+~-]+$`)
)

// openGitHub makes the run's GitHub reader; an empty token reads anonymously.
type openGitHub func(token string) *gitHub

func publicGitHub(token string) *gitHub { return newGitHub(gitHubAPI, token) }

// gitHub reads from public repositories what the raw host does not answer:
// the commit a branch is at and the files of a directory.
type gitHub struct {
	http  *http.Client
	token masked.Secret
	api   string
}

func newGitHub(api, token string) *gitHub {
	client := &http.Client{Timeout: 60 * time.Second, CheckRedirect: sameOrigin}
	return &gitHub{http: client, api: api, token: masked.NewSecret(token)}
}

// sameOrigin follows a renamed repository's redirect and refuses one to
// another scheme or host, where the token must not go.
func sameOrigin(req *http.Request, via []*http.Request) error {
	first := via[0].URL
	if req.URL.Scheme != first.Scheme || req.URL.Host != first.Host || len(via) >= 10 {
		return fmt.Errorf("redirect to %s://%s refused", req.URL.Scheme, req.URL.Host)
	}
	return nil
}

// repoFile is one regular file of a directory: its repository path and the
// hash git gives its content.
type repoFile struct {
	Path string `json:"path"`
	SHA  string `json:"sha"`
	Type string `json:"type"`
}

// files lists the regular files directly under dir at ref, the whole
// directory or an error; "." is the root.
func (g *gitHub) files(ctx context.Context, repo, ref, dir string) ([]repoFile, error) {
	at := "/contents/"
	if dir != "." {
		at += escapePath(dir)
	}
	var all []repoFile
	if err := g.read(ctx, repo, at+"?ref="+url.QueryEscape(ref), &all); err != nil {
		return nil, err
	}
	if all == nil {
		return nil, errors.New("GitHub answered no listing")
	}
	if len(all) >= maxDirEntries {
		return nil, fmt.Errorf("%d entries, so GitHub may have left some out", len(all))
	}
	files := []repoFile{}
	for _, f := range all {
		if f.Type == "file" {
			files = append(files, f)
		}
	}
	return files, nil
}

// branch returns the commit branch is at, or errNotFound when the repository
// is there and the branch is not. A tag of the branch's name is no branch.
func (g *gitHub) branch(ctx context.Context, repo, branch string) (string, error) {
	var ref struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	err := g.read(ctx, repo, "/git/ref/heads/"+escapePath(branch), &ref)
	if errors.Is(err, errNotFound) {
		// GitHub answers the same for a repository it does not show.
		if repoErr := g.read(ctx, repo, "", &struct{}{}); repoErr != nil {
			return "", fmt.Errorf("the repository does not answer: %v", repoErr)
		}
		return "", errNotFound
	}
	return ref.Object.SHA, err
}

func (g *gitHub) read(ctx context.Context, repo, at string, into any) error {
	if err := checkRepo(repo); err != nil {
		return err
	}
	header := http.Header{"Accept": {"application/vnd.github+json"}, "X-Github-Api-Version": {"2022-11-28"}}
	if !g.token.IsZero() {
		header.Set("Authorization", "Bearer "+g.token.Reveal())
	}
	link := g.api + "/repos/" + repo + at
	b, err := fetch(ctx, g.http, link, header)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, into); err != nil {
		return fmt.Errorf("fetch %s: %w", link, err)
	}
	return nil
}

// checkRepo refuses a repository that is not <owner>/<name>, since it becomes
// part of an upstream URL.
func checkRepo(repo string) error {
	_, name, _ := strings.Cut(repo, "/")
	if !repoRE.MatchString(repo) || name == "." || name == ".." {
		return fmt.Errorf("%q is not <owner>/<name>", repo)
	}
	return nil
}

// checkBranch refuses a branch name that is no clean path of plain
// characters, since it becomes part of an upstream URL.
func checkBranch(branch string) error {
	if !branchRE.MatchString(branch) {
		return fmt.Errorf("%q is not a branch name of plain characters", branch)
	}
	return checkRepoPath(branch)
}
