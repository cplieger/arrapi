package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/cplieger/arrapi/v4/releasename/internal/cslex"
)

// report is what changed under one key between two commits, rendered.
type report struct {
	title    string
	labels   []string
	intro    string
	file     string // the watched file as a code span, for a logic key
	why      string
	footer   string
	sections []string
}

func (r *report) empty() bool { return len(r.sections) == 0 }

// maxBodyRunes leaves room within maxIssueRunes for the compare link and the
// marker ci writes around a notice's body.
const maxBodyRunes = maxIssueRunes - 512

// body renders the notice; ci adds the compare link above it. Sections that
// would take it past maxBodyRunes are left out whole, so no cut leaves a
// code block open.
func (r *report) body() string {
	var head strings.Builder
	head.WriteString(r.intro + "\n\n")
	if r.file != "" {
		head.WriteString("- File: " + r.file + "\n")
	}
	if r.why != "" {
		head.WriteString("- Why it is watched: " + r.why + "\n")
	}
	tail := "\n\n" + r.footer + "\n"
	budget := maxBodyRunes - utf8.RuneCountInString(head.String()) - utf8.RuneCountInString(tail) - 200
	var kept []string
	for _, s := range r.sections {
		n := utf8.RuneCountInString(s) + 2
		if n > budget {
			break
		}
		kept = append(kept, s)
		budget -= n
	}
	text := head.String() + "\n" + strings.Join(kept, "\n\n")
	if left := len(r.sections) - len(kept); left > 0 {
		text += fmt.Sprintf("\n\n%d more changes are too long to list here; the compare link shows them.", left)
	}
	return text + tail
}

func (w *watcher) report(ctx context.Context, k watchKey, from, to string) (*report, error) {
	if k.kind == keyLogic {
		return w.logicReport(ctx, k, from, to)
	}
	return w.cfReport(ctx, k, from, to)
}

// listedUntil says when ci closes a notice's issue: once a refresh no longer
// lists it, which a merged refresh past the change brings about.
const listedUntil = "This issue closes once a merged refresh records an upstream commit past this change."

func display(upstream string) string {
	if upstream == upstreamTrash {
		return "TRaSH"
	}
	return strings.ToUpper(upstream[:1]) + upstream[1:]
}

func (w *watcher) cfReport(ctx context.Context, k watchKey, from, to string) (*report, error) {
	r := w.cfHeader(k)
	stems, lists, err := w.keyStems(ctx, k, from, to)
	if err != nil {
		return nil, err
	}
	for _, stem := range stems {
		for _, arr := range slices.Sorted(maps.Keys(w.dirs)) {
			if w.imported[arr][stem] {
				continue
			}
			sec, err := w.fileSection(ctx, arr, stem, from, to, lists[arr])
			if err != nil {
				return nil, err
			}
			if sec != "" {
				r.sections = append(r.sections, sec)
			}
		}
	}
	return r, nil
}

func (w *watcher) cfHeader(k watchKey) *report {
	r := &report{
		labels: []string{labelCandidate},
		footer: "Score-only changes are ignored. " + listedUntil,
	}
	switch k.kind {
	case keyNew:
		r.title = "TRaSH custom format " + k.name + " has a file the import manifest does not list"
		r.intro = "TRaSH Guides has a file for a custom format arrapi imports, at a path the import manifest does not list."
		r.why = "the manifest lists each arr's file of an imported format, so this one needs an entry or a decision to leave it out."
	case keyClass:
		r.labels = []string{labelOutOfModel}
		r.title, r.intro = "TRaSH "+k.name+" formats changed (digest)", "TRaSH Guides changed custom formats that arrapi leaves out of its model."
		if c := w.class(k.name); c != nil {
			r.title = "TRaSH " + c.Title + " formats changed (digest)"
			r.intro = "TRaSH Guides changed custom formats that arrapi leaves out of its model: " + c.Title + "."
			r.why = c.Reason
		}
	default:
		r.title = "TRaSH custom format " + k.name + " changed (not imported)"
		r.intro = "TRaSH Guides changed a custom format that arrapi does not import."
		r.why = "the format names a release variant or label that arrapi could come to read from release names."
	}
	return r
}

// keyStems lists the stems k routes at from or to, sorted, and each arr's
// listings at from and at to.
func (w *watcher) keyStems(ctx context.Context, k watchKey, from, to string) (stems []string, lists map[string][2]map[string]string, err error) {
	lists = map[string][2]map[string]string{}
	routed := map[string]bool{}
	for arr := range w.dirs {
		var pair [2]map[string]string
		for i, ref := range []string{from, to} {
			if pair[i], err = w.listing(ctx, arr, ref); err != nil {
				return nil, nil, err
			}
			for stem := range pair[i] {
				if w.stemKey(stem).key == k.key {
					routed[stem] = true
				}
			}
		}
		lists[arr] = pair
	}
	return slices.Sorted(maps.Keys(routed)), lists, nil
}

func (w *watcher) class(key string) *classDecl {
	for i := range w.m.Watch.Classes {
		if w.m.Watch.Classes[i].Key == key {
			return &w.m.Watch.Classes[i]
		}
	}
	return nil
}

// listing maps each CF stem of arr's directory at ref to its blob hash.
func (w *watcher) listing(ctx context.Context, arr, ref string) (map[string]string, error) {
	id := arr + "@" + ref
	if l, ok := w.lists[id]; ok {
		return l, nil
	}
	entries, err := w.up.entries(ctx, w.repos[upstreamTrash], ref, w.dirs[arr])
	if err != nil {
		return nil, err
	}
	l := map[string]string{}
	for _, e := range entries {
		stem, ok := strings.CutSuffix(path.Base(e.Path), ".json")
		if !ok {
			continue
		}
		if !stemRE.MatchString(stem) {
			return nil, fmt.Errorf("%s at %s: file name %q is outside the watched stem form", w.dirs[arr], ref, runesafeName(e.Path))
		}
		l[stem] = e.SHA
	}
	w.lists[id] = l
	return l, nil
}

// fileSection renders one arr's file of a stem between from and to, or ""
// when nothing but scores and descriptions changed. lists holds arr's
// listings at from and at to.
func (w *watcher) fileSection(ctx context.Context, arr, stem, from, to string, lists [2]map[string]string) (string, error) {
	shaFrom, inFrom := lists[0][stem]
	shaTo, inTo := lists[1][stem]
	if inFrom == inTo && shaFrom == shaTo {
		return "", nil
	}
	mv, err := w.moves(ctx, arr, from, to, lists)
	if err != nil {
		return "", err
	}
	p := w.cfPath(arr, stem)
	var lines []string
	switch {
	case !inFrom:
		lines, err = w.addedLines(ctx, arr, stem, from, to, mv.from[stem])
	case !inTo:
		lines = w.removedLines(arr, mv.to[stem])
	default:
		lines, err = w.changedLines(ctx, p, from, to)
	}
	if err != nil || len(lines) == 0 {
		return "", err
	}
	return "**" + display(arr) + "**, " + codeSpan(p) + ":\n\n- " + strings.Join(lines, "\n- "), nil
}

// addedLines describes a file new at to; old is the stem it moved from, or "".
func (w *watcher) addedLines(ctx context.Context, arr, stem, from, to, old string) ([]string, error) {
	cur, err := w.readCF(ctx, w.cfPath(arr, stem), to)
	if err != nil {
		return nil, err
	}
	if old == "" {
		return append([]string{"New file."}, specLines(&cfDoc{}, cur)...), nil
	}
	prev, err := w.readCF(ctx, w.cfPath(arr, old), from)
	if err != nil {
		return nil, err
	}
	return append([]string{"Moved from " + codeSpan(w.cfPath(arr, old)) + "."}, specLines(prev, cur)...), nil
}

// removedLines describes a file gone at to; dest is the stem it moved to,
// or "". A move to another watched stem is reported there, so it is nil.
func (w *watcher) removedLines(arr, dest string) []string {
	switch {
	case dest == "":
		return []string{"Removed."}
	case w.imported[arr][dest]:
		return []string{"Moved to " + codeSpan(w.cfPath(arr, dest)) + ", a path the import reads."}
	}
	return nil
}

func (w *watcher) changedLines(ctx context.Context, p, from, to string) ([]string, error) {
	prev, err := w.readCF(ctx, p, from)
	if err != nil {
		return nil, err
	}
	cur, err := w.readCF(ctx, p, to)
	if err != nil {
		return nil, err
	}
	return specLines(prev, cur), nil
}

func (w *watcher) cfPath(arr, stem string) string { return w.dirs[arr] + "/" + stem + ".json" }

// moves pairs the files removed and added in arr's directory between from
// and to by trash_id, so a rename reads as one move.
type moves struct {
	to   map[string]string // removed stem -> added stem
	from map[string]string // added stem -> removed stem
}

func (w *watcher) moves(ctx context.Context, arr, from, to string, lists [2]map[string]string) (moves, error) {
	id := arr + "@" + from + ".." + to
	if mv, ok := w.moved[id]; ok {
		return mv, nil
	}
	removed, err := w.trashIDs(ctx, arr, from, lists[0], lists[1])
	if err != nil {
		return moves{}, err
	}
	added, err := w.trashIDs(ctx, arr, to, lists[1], lists[0])
	if err != nil {
		return moves{}, err
	}
	mv := moves{to: map[string]string{}, from: map[string]string{}}
	for tid, old := range removed {
		if dest, ok := added[tid]; ok && old != "" && dest != "" {
			mv.to[old], mv.from[dest] = dest, old
		}
	}
	w.moved[id] = mv
	return mv, nil
}

// trashIDs maps the trash_id of each stem in list but not in other to its
// stem; an id two stems share maps to "".
func (w *watcher) trashIDs(ctx context.Context, arr, ref string, list, other map[string]string) (map[string]string, error) {
	ids := map[string]string{}
	for stem := range list {
		if _, ok := other[stem]; ok {
			continue
		}
		b, err := w.up.file(ctx, w.repos[upstreamTrash], ref, w.cfPath(arr, stem))
		if err != nil {
			return nil, err
		}
		id, err := trashID(b)
		if err != nil || id == "" {
			continue
		}
		if _, dup := ids[id]; dup {
			stem = ""
		}
		ids[id] = stem
	}
	return ids, nil
}

// cfDoc is a CF as the watch compares it: its name and specifications,
// without scores, descriptions or key order.
type cfDoc struct {
	err   error
	name  string
	specs []cfView
}

type cfView struct {
	value          *json.RawMessage // fields.value, when it is the only field
	name, impl     string
	fields         string // canonical JSON
	negate, needed bool
}

func (v *cfView) canonical() string {
	return fmt.Sprintf("%q %q %t %t %s", v.name, v.impl, v.negate, v.needed, v.fields)
}

func (w *watcher) readCF(ctx context.Context, p, ref string) (*cfDoc, error) {
	b, err := w.up.file(ctx, w.repos[upstreamTrash], ref, p)
	if err != nil {
		return nil, err
	}
	return parseCF(b), nil
}

func parseCF(b []byte) *cfDoc {
	doc := &cfDoc{}
	var specs []json.RawMessage
	m, err := objectMembers(b)
	if err == nil {
		err = member(m, "name", &doc.name)
	}
	if err == nil {
		err = member(m, "specifications", &specs)
	}
	for i := 0; err == nil && i < len(specs); i++ {
		var v cfView
		if v, err = viewSpec(specs[i]); err != nil {
			err = fmt.Errorf("specification %d: %w", i, err)
		}
		doc.specs = append(doc.specs, v)
	}
	if err != nil {
		return &cfDoc{err: err}
	}
	return doc
}

func viewSpec(b []byte) (cfView, error) {
	s, fields, err := readSpec(b)
	if err != nil {
		return cfView{}, err
	}
	canon, err := json.Marshal(fields)
	if err != nil {
		return cfView{}, err
	}
	v := cfView{name: s.Name, impl: s.Implementation, negate: s.Negate, needed: s.Required, fields: string(canon)}
	if val, ok := fields["value"]; ok && len(fields) == 1 {
		v.value = &val
	}
	return v, nil
}

// specLines lists how cur's name and specifications differ from prev's, nil
// when they agree; a zero prev lists each of cur's as added.
func specLines(prev, cur *cfDoc) []string {
	if cur.err != nil {
		return []string{"The file is not a readable custom format: " + codeSpan(cur.err.Error()) + "."}
	}
	var lines []string
	if prev.err == nil && prev.name != "" && prev.name != cur.name {
		lines = append(lines, "Name changed from "+codeSpan(prev.name)+" to "+codeSpan(cur.name)+".")
	}
	before, after := prev.byName(), cur.byName()
	keys := slices.Collect(maps.Keys(before))
	for key := range after {
		if _, ok := before[key]; !ok {
			keys = append(keys, key)
		}
	}
	slices.SortFunc(keys, specRef.compare)
	for _, key := range keys {
		o, inPrev := before[key]
		n, inCur := after[key]
		switch {
		case !inPrev:
			lines = append(lines, specLabel(key, n)+": added, "+fieldText(n)+".")
		case !inCur:
			lines = append(lines, specLabel(key, o)+": removed.")
		case o.canonical() != n.canonical():
			lines = append(lines, specLabel(key, n)+": "+strings.Join(specChanges(o, n), "; ")+".")
		}
	}
	return lines
}

// specRef names a specification of a CF by its name and which occurrence
// of that name it is, counting from 1.
type specRef struct {
	name       string
	occurrence int
}

func (r specRef) compare(o specRef) int {
	return cmp.Or(strings.Compare(r.name, o.name), cmp.Compare(r.occurrence, o.occurrence))
}

func (d *cfDoc) byName() map[specRef]*cfView {
	out := map[specRef]*cfView{}
	if d.err != nil {
		return out
	}
	count := map[string]int{}
	for i := range d.specs {
		v := &d.specs[i]
		count[v.name]++
		out[specRef{name: v.name, occurrence: count[v.name]}] = v
	}
	return out
}

func specLabel(key specRef, v *cfView) string {
	label := codeSpan(key.name)
	if key.occurrence > 1 {
		label += " (occurrence " + strconv.Itoa(key.occurrence) + ")"
	}
	attrs := []string{codeSpan(v.impl)}
	if v.needed {
		attrs = append(attrs, "required")
	}
	if v.negate {
		attrs = append(attrs, "negated")
	}
	return label + " (" + strings.Join(attrs, ", ") + ")"
}

func fieldText(v *cfView) string {
	if v.value == nil {
		return "fields " + codeSpan(v.fields)
	}
	return "value " + valueText(*v.value)
}

func valueText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return codeSpan(s)
	}
	return codeSpan(string(raw))
}

func specChanges(o, n *cfView) []string {
	var out []string
	if o.impl != n.impl {
		out = append(out, "implementation changed from "+codeSpan(o.impl)+" to "+codeSpan(n.impl))
	}
	if o.needed != n.needed {
		out = append(out, flip(n.needed, "required"))
	}
	if o.negate != n.negate {
		out = append(out, flip(n.negate, "negated"))
	}
	switch {
	case o.fields == n.fields:
	case o.value != nil && n.value != nil:
		out = append(out, "value changed from "+valueText(*o.value)+" to "+valueText(*n.value))
	default:
		out = append(out, "fields changed from "+codeSpan(o.fields)+" to "+codeSpan(n.fields))
	}
	return out
}

func flip(now bool, what string) string {
	if now {
		return "now " + what
	}
	return "no longer " + what
}

func (w *watcher) logicReport(ctx context.Context, k watchKey, from, to string) (*report, error) {
	arr := k.upstream
	r := &report{
		title:  display(arr) + " " + path.Base(k.name) + " logic changed outside the imported patterns",
		labels: []string{labelCandidate},
		intro:  display(arr) + " changed parsing logic outside the patterns arrapi imports from this file.",
		file:   codeSpan(k.name),
		why:    "a parsing change outside the imported patterns can change how releases are read.",
		footer: "The watch leaves out comments, blank lines and indentation, and counts each other run of spacing outside string and character literals as one space; it reads an interpolated string whole, and a moved line break still shows. " + listedUntil,
	}
	prev, prevErr := w.up.file(ctx, w.repos[arr], from, k.name)
	cur, curErr := w.up.file(ctx, w.repos[arr], to, k.name)
	for _, err := range []error{prevErr, curErr} {
		if err != nil && !errors.Is(err, errNotFound) {
			return nil, err
		}
	}
	switch {
	case prevErr != nil && curErr != nil:
		return r, nil
	case curErr != nil:
		r.sections = []string{"The file is gone at " + codeSpan(to[:7]) + ": removed or moved."}
		return r, nil
	case prevErr != nil:
		r.sections = []string{"The file is new since " + codeSpan(from[:7]) + "."}
		return r, nil
	}
	a, err := w.codeLines(prev, k)
	b, bErr := w.codeLines(cur, k)
	if bErr != nil {
		err = bErr
	}
	if err != nil {
		if !bytes.Equal(prev, cur) {
			r.sections = []string{"The watch could not read the file's code, so it compared its bytes: " + codeSpan(err.Error()) + "."}
			r.footer = "Every byte counts in this compare, comments and spacing included. " + listedUntil
		}
		return r, nil
	}
	if d := lineDiff(a, b); len(d) > 0 {
		r.sections = []string{"Changed lines, leaving out comments, blank lines and the imported declarations:\n\n" + codeBlock("diff", d, maxDiffLines)}
	}
	return r, nil
}

// codeLines is src's code with comments and the manifest's declarations
// from this file blanked, one line per non-blank line, its whitespace
// collapsed outside the string and character literal tokens and the
// directive tokens (from a # to its line end), which keep every byte. A
// directive token survives masking; a literal keeps its bytes only outside
// a masked span; a masked line break still splits. A declaration renamed upstream is not
// found, so it shows as a change. Source.Code's refusal of a conditional
// sends the caller to its byte compare.
func (w *watcher) codeLines(src []byte, k watchKey) ([]string, error) {
	s, err := cslex.Lex(src)
	if err != nil {
		return nil, err
	}
	code, err := s.Code()
	if err != nil {
		return nil, err
	}
	keep, directive, breaks := byteMarks(&s, src)
	text := bytes.Clone(src)
	for _, sp := range slices.Concat(s.Comments, w.declSpans(code, k)) {
		for i := sp[0]; i < sp[1]; i++ {
			if directive[i] {
				continue
			}
			keep[i] = false
			if !breaks[i] {
				text[i] = ' '
			}
		}
	}
	return collapse(text, keep), nil
}

// byteMarks marks src's bytes: keep for the string and character literals
// and the directive lines, directive for the directive lines, breaks for the
// line breaks.
func byteMarks(s *cslex.Source, src []byte) (keep, directive, breaks []bool) {
	keep, directive, breaks = make([]bool, len(src)), make([]bool, len(src)), make([]bool, len(src))
	for _, t := range s.Tokens {
		switch t.Kind {
		case cslex.String, cslex.Char, cslex.Interp:
			mark(keep, t.Start, t.End)
		case cslex.Directive:
			mark(keep, t.Start, t.End)
			mark(directive, t.Start, t.End)
		}
	}
	str := string(src)
	for i := 0; i < len(str); i++ {
		if n := cslex.LineBreak(str[i:]); n > 0 {
			mark(breaks, i, i+n)
			i += n - 1
		}
	}
	return keep, directive, breaks
}

func mark(m []bool, from, to int) {
	for i := from; i < to; i++ {
		m[i] = true
	}
}

// collapse splits text into its non-blank lines, each run of spacing
// outside the kept bytes written as one space.
func collapse(text []byte, keep []bool) []string {
	var (
		lines []string
		line  []byte
		gap   bool
	)
	s := string(text)
	for i := 0; i < len(s); {
		if n := cslex.LineBreak(s[i:]); n > 0 && !keep[i] {
			if len(line) > 0 {
				lines = append(lines, string(line))
			}
			line, gap, i = line[:0], false, i+n
			continue
		}
		switch c := s[i]; {
		case keep[i] || !isSpacing(c):
			if gap && len(line) > 0 {
				line = append(line, ' ')
			}
			line, gap = append(line, c), false
		default:
			gap = true
		}
		i++
	}
	if len(line) > 0 {
		lines = append(lines, string(line))
	}
	return lines
}

// isSpacing reports whether c is a space, tab, vertical tab or form feed.
func isSpacing(c byte) bool { return c == ' ' || c == '\t' || c == '\v' || c == '\f' }

// declSpans are the byte spans of the manifest's declarations from k's
// file, each from its type to its end; one with no end is left visible.
func (w *watcher) declSpans(code []cslex.Token, k watchKey) [][2]int {
	var spans [][2]int
	for i := range w.m.Symbols {
		s := &w.m.Symbols[i]
		if s.Upstream != k.upstream || s.Path != k.name {
			continue
		}
		d, err := findDecl(code, s.Symbol, s.Kind)
		if err != nil {
			continue
		}
		if end, ok := declEnd(code, d, s.Kind == kindEnum); ok {
			spans = append(spans, [2]int{code[d.first].Start, end})
		}
	}
	return spans
}

// declEnd is the byte offset after declaration d: the ; that ends its
// member's head, or its initializer's block and the ; after it, or an enum's
// block; ok is false when it ends otherwise.
func declEnd(code []cslex.Token, d decl, enum bool) (int, bool) {
	if d.end >= len(code) {
		return 0, false
	}
	switch t := code[d.end]; {
	case t.Is(cslex.Punct, ";") && !enum:
		return t.End, true
	case t.Is(cslex.Punct, "{"):
		r := &tokReader{toks: code, pos: d.end + 1}
		if _, err := r.until("}"); err != nil {
			return 0, false
		}
		if enum {
			return code[r.pos-1].End, true
		}
		if end := r.peek(); end.Is(cslex.Punct, ";") {
			return end.End, true
		}
	}
	return 0, false
}
