package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cplieger/go/textsafe"
)

const (
	defaultRawBase = "https://raw.githubusercontent.com"
	defaultAPIBase = "https://api.github.com"
	maxFileBytes   = 8 << 20
)

var errNotFound = errors.New("not found")

// upstream reads files at a commit, each at most once per run.
type upstream struct {
	client  *http.Client
	cache   map[string][]byte
	heads   map[string]string // owner/name@branch -> its commit
	rawBase string
	apiBase string
}

// newUpstream reads raw files from rawBase and the REST API at apiBase. A
// non-empty token authenticates the API calls only.
func newUpstream(rawBase, apiBase, token string) *upstream {
	apiBase = strings.TrimSuffix(apiBase, "/")
	client := &http.Client{Timeout: 60 * time.Second}
	if token != "" {
		client.Transport = &apiAuth{base: http.DefaultTransport, prefix: apiBase + "/", token: token}
	}
	return &upstream{
		client:  client,
		rawBase: strings.TrimSuffix(rawBase, "/"),
		apiBase: apiBase,
		cache:   map[string][]byte{},
		heads:   map[string]string{},
	}
}

// apiAuth adds the token to requests under prefix only, so raw file reads
// never carry it.
type apiAuth struct {
	base          http.RoundTripper
	prefix, token string
}

func (a *apiAuth) RoundTrip(req *http.Request) (*http.Response, error) {
	if !strings.HasPrefix(req.URL.String(), a.prefix) {
		return a.base.RoundTrip(req)
	}
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+a.token)
	return a.base.RoundTrip(req)
}

func (u *upstream) file(ctx context.Context, repo, ref, path string) ([]byte, error) {
	return u.cached(ctx, u.rawBase+"/"+repo+"/"+ref+"/"+escapePath(path), "")
}

// escapePath escapes each segment of a slash path for a URL path.
func escapePath(p string) string {
	segments := strings.Split(p, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	return strings.Join(segments, "/")
}

// dirEntry is one file of a directory listing; SHA is its blob hash.
type dirEntry struct {
	Path string `json:"path"`
	Type string `json:"type"`
	SHA  string `json:"sha"`
}

// maxDirEntries is where the contents API stops listing a directory.
const maxDirEntries = 1000

// entries lists the files directly under path.
func (u *upstream) entries(ctx context.Context, repo, ref, path string) ([]dirEntry, error) {
	link := u.apiBase + "/repos/" + repo + "/contents/" + escapePath(path) + "?ref=" + url.QueryEscape(ref)
	b, err := u.cached(ctx, link, "")
	if err != nil {
		return nil, err
	}
	var all []dirEntry
	if err := json.Unmarshal(b, &all); err != nil {
		return nil, fmt.Errorf("list %s: %w", path, err)
	}
	if len(all) >= maxDirEntries {
		return nil, fmt.Errorf("list %s: %d entries, the contents API's limit, so the listing may be cut", path, len(all))
	}
	var files []dirEntry
	for _, e := range all {
		if e.Type == "file" {
			files = append(files, e)
		}
	}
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
// branch reads one commit. git/ref/ answers one exact ref, where commits/
// also takes a tag or a SHA prefix:
// https://docs.github.com/en/rest/git/refs#get-a-reference
func (u *upstream) head(ctx context.Context, repo, branch string) (string, error) {
	if sha, ok := u.heads[repo+"@"+branch]; ok {
		return sha, nil
	}
	b, err := u.get(ctx, u.apiBase+"/repos/"+repo+"/git/ref/heads/"+branch, "application/vnd.github+json")
	if err != nil {
		return "", err
	}
	var ref struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if err := json.Unmarshal(b, &ref); err != nil {
		return "", fmt.Errorf("%s %s head: %w", repo, branch, err)
	}
	if !commitHex.MatchString(ref.Object.SHA) {
		return "", fmt.Errorf("%s %s: head %q is not a 40-hex commit", repo, branch, textsafe.SanitizeSingleLineBounded(ref.Object.SHA, 80))
	}
	u.heads[repo+"@"+branch] = ref.Object.SHA
	return ref.Object.SHA, nil
}

func (u *upstream) cached(ctx context.Context, link, accept string) ([]byte, error) {
	if b, ok := u.cache[link]; ok {
		return b, nil
	}
	b, err := u.get(ctx, link, accept)
	if err != nil {
		return nil, err
	}
	u.cache[link] = b
	return b, nil
}

// get reads link, which is always the -raw or -api base joined with a
// manifest path and a commit or branch; the operator picks the bases.
func (u *upstream) get(ctx context.Context, link, accept string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, http.NoBody)
	if err != nil {
		return nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := u.client.Do(req)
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
