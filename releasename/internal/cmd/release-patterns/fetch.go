package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultRawBase = "https://raw.githubusercontent.com"
	maxFileBytes   = 8 << 20
)

var errNotFound = errors.New("not found")

// upstream keeps each branch head, directory listing and file it read for
// the run, so every reader sees one state. Heads and listings come from
// GitHub's API; file bytes come from the raw host at a resolved commit, which
// bills no API quota and never sees the token.
type upstream struct {
	hub     *gitHub
	raw     *http.Client
	cache   map[string][]byte     // raw URL -> the file's bytes
	lists   map[string][]repoFile // owner/name@ref:dir -> its files
	heads   map[string]string     // owner/name@branch -> its commit
	rawBase string
}

func newUpstream(rawBase string, hub *gitHub) *upstream {
	return &upstream{
		hub:     hub,
		raw:     &http.Client{Timeout: 60 * time.Second},
		rawBase: strings.TrimSuffix(rawBase, "/"),
		cache:   map[string][]byte{},
		lists:   map[string][]repoFile{},
		heads:   map[string]string{},
	}
}

func (u *upstream) file(ctx context.Context, repo, commit, path string) ([]byte, error) {
	link := u.rawBase + "/" + repo + "/" + commit + "/" + escapePath(path)
	if b, ok := u.cache[link]; ok {
		return b, nil
	}
	b, err := fetch(ctx, u.raw, link, nil)
	if err != nil {
		return nil, err
	}
	u.cache[link] = b
	return b, nil
}

// escapePath escapes each segment of a slash path for a URL path.
func escapePath(p string) string {
	segments := strings.Split(p, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	return strings.Join(segments, "/")
}

// entries lists the regular files directly under dir at ref, the whole
// directory or an error.
func (u *upstream) entries(ctx context.Context, repo, ref, dir string) ([]repoFile, error) {
	key := repo + "@" + ref + ":" + dir
	if files, ok := u.lists[key]; ok {
		return files, nil
	}
	files, err := u.hub.files(ctx, repo, ref, dir)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", dir, err)
	}
	u.lists[key] = files
	return files, nil
}

// dir lists the files directly under path, by repository path.
func (u *upstream) dir(ctx context.Context, repo, ref, path string) ([]string, error) {
	entries, err := u.entries(ctx, repo, ref, path)
	if err != nil {
		return nil, err
	}
	files := make([]string, len(entries))
	for i, e := range entries {
		files[i] = e.Path
	}
	return files, nil
}

// head resolves branch to its commit once per run, so every reader of a
// branch reads one commit.
func (u *upstream) head(ctx context.Context, repo, branch string) (string, error) {
	key := repo + "@" + branch
	if sha, ok := u.heads[key]; ok {
		return sha, nil
	}
	sha, err := u.hub.branch(ctx, repo, branch)
	if err != nil {
		return "", fmt.Errorf("%s %s head: %w", repo, branch, err)
	}
	if !commitHex.MatchString(sha) {
		return "", fmt.Errorf("%s %s: head %q is not a 40-hex commit", repo, branch, sha)
	}
	u.heads[key] = sha
	return sha, nil
}

// fetch reads link whole; errNotFound is its 404.
func fetch(ctx context.Context, client *http.Client, link string, header http.Header) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, http.NoBody)
	if err != nil {
		return nil, err
	}
	maps.Copy(req.Header, header)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, fmt.Errorf("fetch %s: %w", link, errNotFound)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("fetch %s: status %d", link, resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", link, err)
	}
	if len(b) > maxFileBytes {
		return nil, fmt.Errorf("fetch %s: over %d bytes", link, maxFileBytes)
	}
	return b, nil
}
