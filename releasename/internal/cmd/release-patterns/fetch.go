package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cplieger/forgeapi/v3"
	"github.com/cplieger/go/masked"
)

const (
	defaultRawBase = "https://raw.githubusercontent.com"
	maxFileBytes   = 8 << 20
)

var errNotFound = errors.New("not found")

// openForge opens the GitHub client a run reads branch heads and directory
// listings through; an empty token opens an anonymous one.
type openForge func(ctx context.Context, token string) (*forgeapi.Client, error)

// openGitHub opens a client on github.com. GitHub serves both reads
// anonymously, so generate needs no token.
func openGitHub(ctx context.Context, token string) (*forgeapi.Client, error) {
	conn := forgeapi.Connection{WebBaseURL: "https://github.com", Family: forgeapi.FamilyGitHub}
	if token == "" {
		conn.Anonymous = true
		return forgeapi.Open(ctx, conn)
	}
	src, err := forgeapi.NewStaticSource(conn, masked.NewSecret(token))
	if err != nil {
		return nil, err
	}
	conn.Credential = src
	return forgeapi.Open(ctx, conn)
}

// upstream reads each branch head, directory listing and file at most once
// per run: heads and listings through the forge client, file bytes at a
// resolved commit from the raw host, which bills no API quota and never
// sees the token.
type upstream struct {
	forge   *forgeapi.Client
	raw     *http.Client
	cache   map[string][]byte              // raw URL -> the file's bytes
	lists   map[string][]forgeapi.DirEntry // owner/name@ref:dir -> its files
	heads   map[string]string              // owner/name@branch -> its commit
	rawBase string
}

// newUpstream reads raw files from rawBase and the rest through forge.
func newUpstream(rawBase string, forge *forgeapi.Client) *upstream {
	return &upstream{
		forge:   forge,
		raw:     &http.Client{Timeout: 60 * time.Second},
		rawBase: strings.TrimSuffix(rawBase, "/"),
		cache:   map[string][]byte{},
		lists:   map[string][]forgeapi.DirEntry{},
		heads:   map[string]string{},
	}
}

func (u *upstream) file(ctx context.Context, repo, commit, path string) ([]byte, error) {
	link := u.rawBase + "/" + repo + "/" + commit + "/" + escapePath(path)
	if b, ok := u.cache[link]; ok {
		return b, nil
	}
	b, err := u.get(ctx, link)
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
// directory or an error: ListAll refuses a listing the forge cut short.
func (u *upstream) entries(ctx context.Context, repo, ref, dir string) ([]forgeapi.DirEntry, error) {
	key := repo + "@" + ref + ":" + dir
	if files, ok := u.lists[key]; ok {
		return files, nil
	}
	r, err := forgeapi.RepoAt(forgeapi.FamilyGitHub, repo)
	if err != nil {
		return nil, err
	}
	at := forgeapi.TreePath{Ref: ref, Path: dir}
	all, err := forgeapi.ListAll(ctx, func(ctx context.Context, opts ...forgeapi.ListOption) (forgeapi.Page[forgeapi.DirEntry], error) {
		return u.forge.ListDir(ctx, r, at, opts...)
	}, func(e forgeapi.DirEntry) string { return e.Path })
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", dir, notFound(err))
	}
	files := []forgeapi.DirEntry{}
	for _, e := range all {
		if e.Kind == forgeapi.EntryFile {
			files = append(files, e)
		}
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
// branch reads one commit. The heads/ form names the branch alone, never a
// tag or a commit id spelled like it.
func (u *upstream) head(ctx context.Context, repo, branch string) (string, error) {
	key := repo + "@" + branch
	if sha, ok := u.heads[key]; ok {
		return sha, nil
	}
	r, err := forgeapi.RepoAt(forgeapi.FamilyGitHub, repo)
	if err != nil {
		return "", err
	}
	c, err := u.forge.ResolveRef(ctx, r, "heads/"+branch)
	if err != nil {
		return "", fmt.Errorf("%s %s head: %w", repo, branch, notFound(err))
	}
	u.heads[key] = c.SHA
	return c.SHA, nil
}

// notFound adds errNotFound to a forge refusal of a ref or path the
// repository lacks, so callers test one not-found for both hosts.
func notFound(err error) error {
	if fe, ok := errors.AsType[*forgeapi.Error](err); ok && fe.Kind == forgeapi.KindNotFound {
		return fmt.Errorf("%w: %w", errNotFound, err)
	}
	return err
}

// get reads link, which is always the -raw base joined with a manifest path
// and a commit; the operator picks the base.
func (u *upstream) get(ctx context.Context, link string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := u.raw.Do(req)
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
