package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/cplieger/forgeapi/v3"
)

// setsDir holds the episode sets, one directory each: the donor files a
// set's table is generated from, copied from one upstream line, and the
// manifest.json that names the line.
const setsDir = upstreamDir + "/episode/testdata"

type episodeSet struct {
	Files      map[string]donorFile `json:"files"` // by file name in the set's directory
	Commit     string               `json:"commit"`
	Repository string               `json:"repository"`
	Branch     string               `json:"branch"`
	dir        string               // the set's directory name
	upstream   string               // the patterns.manifest.json upstream of Repository
	repo       string               // Repository as owner/name
}

// donorFile is one copied file; the episode package's TestDonorManifest
// holds the copy to SHA256.
type donorFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

func readSets(root string, m *manifest) ([]episodeSet, error) {
	entries, err := os.ReadDir(rootPath(root, setsDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var sets []episodeSet
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		s, err := readSet(root, e.Name(), m)
		if err != nil {
			return nil, fmt.Errorf("episode set %s: %w", e.Name(), err)
		}
		sets = append(sets, s)
	}
	return sets, nil
}

func readSet(root, dir string, m *manifest) (episodeSet, error) {
	if !watchKeyRE.MatchString(dir) {
		return episodeSet{}, errors.New("a set's directory name is of [a-z0-9-]")
	}
	b, err := os.ReadFile(rootPath(root, setsDir+"/"+dir+"/manifest.json"))
	if err != nil {
		return episodeSet{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var s episodeSet
	if err = dec.Decode(&s); err != nil {
		return episodeSet{}, fmt.Errorf("manifest.json: %w", err)
	}
	s.dir = dir
	err = s.validate(m)
	return s, err
}

func (s *episodeSet) validate(m *manifest) error {
	if repo, ok := strings.CutPrefix(s.Repository, "https://github.com/"); ok {
		for name, u := range m.Upstreams {
			if u.Repo == repo {
				s.upstream, s.repo = name, repo
			}
		}
	}
	switch {
	case s.upstream == "":
		return fmt.Errorf("repository %q is no upstream of %s", s.Repository, path.Base(manifestFile))
	case !commitHex.MatchString(s.Commit):
		return fmt.Errorf("commit %q is not a 40-hex commit", s.Commit)
	case s.Branch == "":
		return errors.New("manifest.json names no branch, the line the set tracks")
	case len(s.Files) == 0:
		return errors.New("manifest.json lists no donor file")
	}
	if err := forgeapi.ValidateRef(s.Branch); err != nil {
		return fmt.Errorf("branch %q: %w", s.Branch, err)
	}
	for _, name := range slices.Sorted(maps.Keys(s.Files)) {
		p := s.Files[name].Path
		if err := checkRepoPath(p); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if path.Base(p) != name {
			return fmt.Errorf("%s: path %q names another file", name, p)
		}
	}
	return nil
}

func setNotices(ctx context.Context, up *upstream, root string, sets []episodeSet) ([]notice, error) {
	var out []notice
	for i := range sets {
		n, ok, err := setNotice(ctx, up, root, &sets[i])
		if err != nil {
			return nil, fmt.Errorf("episode set %s: %w", sets[i].dir, err)
		}
		if ok {
			out = append(out, n)
		}
	}
	return out, nil
}

// setNotice compares each donor file's copy with the file at the head of s's
// branch. The checkout stores text with LF line breaks (.gitattributes), so
// the head's CRLF breaks are compared as LF.
func setNotice(ctx context.Context, up *upstream, root string, s *episodeSet) (notice, bool, error) {
	head, err := up.head(ctx, s.repo, s.Branch)
	if errors.Is(err, errNotFound) {
		return goneBranchNotice(s), true, nil
	}
	if err != nil {
		return notice{}, false, err
	}
	var paths, sections []string
	for _, name := range slices.Sorted(maps.Keys(s.Files)) {
		f := s.Files[name]
		copied, err := os.ReadFile(rootPath(root, setsDir+"/"+s.dir+"/"+name))
		if err != nil {
			return notice{}, false, err
		}
		cur, err := up.file(ctx, s.repo, head, f.Path)
		switch {
		case errors.Is(err, errNotFound):
			sections = append(sections, codeSpan(f.Path)+": gone at "+codeSpan(head[:7])+", removed or moved.")
		case err != nil:
			return notice{}, false, err
		default:
			cur = bytes.ReplaceAll(cur, []byte("\r\n"), []byte("\n"))
			if bytes.Equal(copied, cur) {
				continue
			}
			d := lineDiff(strings.Split(string(copied), "\n"), strings.Split(string(cur), "\n"))
			sections = append(sections, codeSpan(f.Path)+":\n\n"+diffBlock(d, maxDiffLines))
		}
		paths = append(paths, codeSpan(f.Path))
	}
	if len(sections) == 0 {
		return notice{}, false, nil
	}
	if head == s.Commit {
		head = ""
	}
	return changedNotice(s, paths, sections, head), true, nil
}

// changedNotice is s's notice of the donor files paths names, which differ
// from the line's head as sections show; a head of "" names no compare
// window.
func changedNotice(s *episodeSet, paths, sections []string, head string) notice {
	r := &report{
		labels: []string{labelCandidate},
		intro: "The files the episode set " + codeSpan(s.dir) + " is generated from, in " + codeSpan(setsDir+"/"+s.dir) +
			", differ from " + display(s.upstream) + "'s " + codeSpan(s.Branch) + " head: " + strings.Join(paths, ", ") + ".",
		why: "the set's table is generated from these files and the episode reader follows their code, so any change can change a reading.",
		footer: "Regenerate the set at the head: copy each listed file at the head into the set's directory, or drop or move one gone there; " +
			"when a project file's package version moved, copy that package's files at the new version into its folder and record them in that folder's `manifest.json`; " +
			"record the head and each copy's sha256 in the set's `manifest.json`; rewrite the set's table with `go test -run TestRuleTables -update` in `" + upstreamDir + "/episode`; " +
			"and re-record the " + display(s.upstream) + " answers the set's tests hold. The next accepted refresh that finds every donor file equal to the line's head closes this issue.",
		sections: sections,
	}
	return setNoticeOf(s, fmt.Sprintf("The episode set %s differs from %s %s: regenerate it", s.dir, display(s.upstream), s.Branch), r, head)
}

func goneBranchNotice(s *episodeSet) notice {
	r := &report{
		labels:   []string{labelCandidate},
		intro:    "The episode set " + codeSpan(s.dir) + " tracks " + display(s.upstream) + "'s " + codeSpan(s.Branch) + " line, and the branch is gone.",
		sections: []string{"The set stays at " + codeSpan(s.Commit[:7]) + ". Name the line it tracks in its " + codeSpan("manifest.json") + "."},
		footer:   "The next accepted refresh that finds the branch, with every donor file equal to its head, closes this issue.",
	}
	return setNoticeOf(s, fmt.Sprintf("%s has no branch %s, the line the episode set %s tracks", display(s.upstream), s.Branch, s.dir), r, "")
}

// setNoticeOf is s's notice of r; a head of "" names no compare window.
func setNoticeOf(s *episodeSet, title string, r *report, head string) notice {
	n := notice{ID: noticeID("set-" + s.dir), Title: bounded(title, maxTitleRunes), Body: r.body(), Labels: r.labels, Upstream: s.upstream, regenerate: true}
	if head != "" {
		n.From, n.To = s.Commit, head
	}
	return n
}
