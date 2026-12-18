// SPDX-License-Identifier: GPL-3.0-or-later
// SPDX-FileCopyrightText: 2026 cplieger

package extract

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Slot delimiters in an annotated pattern. A donor pattern holding either
// cannot be annotated, so its rule fails generation as unannotated.
const (
	slotOpen  = '«'
	slotClose = '»'
)

// Marked is one report pattern with its marker slots made capture groups.
type Marked struct {
	Pattern string   // the donor pattern with each slot wrapped as (?<_m<N>>...)
	Sites   []Site   // each numeric group occurrence with a slot before it, in pattern order
	Spells  []string // per slot N, the marker runes it writes as literals: '-', '[', '#', '~'
}

// Site is one numeric group occurrence and its slot chain, nearest slot
// first.
type Site struct {
	Group string
	Chain []int
}

// ParseMarkers reads an annotation file: one annotated pattern per line, #
// lines and blank lines skipped. It returns the entries by donor pattern.
func ParseMarkers(src []byte) (map[string]string, error) {
	out := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(src))
	sc.Buffer(nil, 1<<20)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		plain := strings.NewReplacer(string(slotOpen), "", string(slotClose), "").Replace(line)
		if _, dup := out[plain]; dup {
			return nil, fmt.Errorf("markers line %d: pattern annotated twice", n)
		}
		out[plain] = line
	}
	return out, sc.Err()
}

// Mark turns an annotated pattern into its marked pattern and the slot
// chains of the numeric groups in numbers. It fails on a donor construct
// scan refuses, on a slot edge inside a donor token, on a slot checkSlot
// refuses or that is in no site's chain, and on a numeric group inside an
// assertion or a group of its own name. The caller passes only patterns
// compiled without IgnorePatternWhitespace.
func Mark(annotated string, numbers []string) (Marked, error) {
	plain, edges, err := stripSlots(annotated)
	if err != nil {
		return Marked{}, err
	}
	donor, err := scan(plain)
	if err != nil {
		return Marked{}, err
	}
	toks, err := withSlots(donor, edges, len(plain))
	if err != nil {
		return Marked{}, err
	}
	slots, err := structure(toks)
	if err != nil {
		return Marked{}, err
	}
	out, err := wrapSlots(toks)
	if err != nil {
		return Marked{}, err
	}
	out.Sites, err = sites(toks, numbers, slots)
	return out, err
}

// wrapSlots writes the marked pattern and checks each slot.
func wrapSlots(toks []tok) (Marked, error) {
	var out Marked
	var b strings.Builder
	for k, t := range toks {
		next := k+1 < len(toks) && toks[k+1].quant
		switch t.text {
		case string(slotOpen):
			if next {
				return Marked{}, fmt.Errorf("byte %d: slot starts with a quantifier", t.at)
			}
			fmt.Fprintf(&b, "(?<_m%d>", t.slot)
		case string(slotClose):
			spells, err := checkSlot(toks, t.pair, k)
			if err != nil {
				return Marked{}, fmt.Errorf("slot %d: %w", t.slot, err)
			}
			if next {
				return Marked{}, fmt.Errorf("slot %d: a quantifier follows it", t.slot)
			}
			out.Spells = append(out.Spells, spells)
			b.WriteString(")")
		default:
			b.WriteString(t.text)
		}
	}
	out.Pattern = b.String()
	return out, nil
}

// edge is a slot delimiter at a byte offset of the donor pattern.
type edge struct {
	at   int
	open bool
}

// stripSlots removes « and » from an annotated pattern, keeping where each
// was. Slots alternate and never nest.
func stripSlots(annotated string) (string, []edge, error) {
	var b strings.Builder
	var edges []edge
	for _, r := range annotated {
		if r != slotOpen && r != slotClose {
			b.WriteRune(r)
			continue
		}
		open := r == slotOpen
		if len(edges) > 0 && edges[len(edges)-1].open == open || len(edges) == 0 && !open {
			return "", nil, fmt.Errorf("byte %d: unpaired %c", b.Len(), r)
		}
		edges = append(edges, edge{at: b.Len(), open: open})
	}
	if len(edges)%2 != 0 {
		return "", nil, errors.New("unclosed slot")
	}
	return b.String(), edges, nil
}

// withSlots inserts the slot delimiters into the donor tokens; each must
// fall between two tokens.
func withSlots(donor []tok, edges []edge, end int) ([]tok, error) {
	out := make([]tok, 0, len(donor)+len(edges))
	k := 0
	for _, t := range append(donor, tok{at: end}) {
		for ; k < len(edges) && edges[k].at <= t.at; k++ {
			if edges[k].at < t.at {
				return nil, fmt.Errorf("byte %d: a slot edge inside %s", edges[k].at, out[len(out)-1].text)
			}
			d := string(slotClose)
			if edges[k].open {
				d = string(slotOpen)
			}
			out = append(out, tok{text: d, at: t.at})
		}
		if t.text != "" {
			out = append(out, t)
		}
	}
	return out, nil
}

// structure is the one pass that places every token in the pattern's group
// tree: it pairs each group's edges and each slot's delimiters, numbers the
// slots, and records each token's innermost group, its slot and whether it
// sits in an assertion. It returns the slot count, and fails on a ) that
// closes no group and on an unclosed group.
func structure(toks []tok) (int, error) {
	var groups []int
	slot, slots, openAt := -1, 0, -1
	for k := range toks {
		t := &toks[k]
		t.parent, t.slot = -1, slot
		if n := len(groups); n > 0 {
			t.parent = groups[n-1]
			t.inLook = toks[t.parent].inLook || toks[t.parent].look
		}
		switch t.text {
		case ")":
			if len(groups) == 0 {
				return 0, fmt.Errorf("byte %d: a ) that closes no group", t.at)
			}
			groups = groups[:len(groups)-1]
			o := &toks[t.parent]
			t.pair, o.pair = t.parent, k
			t.parent, t.inLook = o.parent, o.inLook
		case "|":
			if t.parent >= 0 {
				toks[t.parent].alt = true
			}
		case string(slotOpen):
			slot, openAt = slots, k
			t.slot = slot
		case string(slotClose):
			t.pair, toks[openAt].pair = openAt, k
			slot, slots = -1, slots+1
		}
		if t.open {
			groups = append(groups, k)
		}
	}
	if len(groups) > 0 {
		return 0, fmt.Errorf("byte %d: an unclosed group", toks[groups[0]].at)
	}
	return slots, nil
}

// sites lists each numeric group occurrence with a non-empty chain. It fails
// on a numeric group inside an assertion, whose capture can share its end
// with another occurrence's, or inside a group of its own name, whose
// captures share its start; and on a slot in no site's chain.
func sites(toks []tok, numbers []string, slots int) ([]Site, error) {
	used := make([]bool, slots)
	var out []Site
	for k := range toks {
		t := &toks[k]
		name := t.groupName()
		if !slices.Contains(numbers, name) {
			continue
		}
		switch {
		case t.inLook:
			return nil, fmt.Errorf("byte %d: numeric group %s inside an assertion", t.at, name)
		case inOwnName(toks, k):
			return nil, fmt.Errorf("byte %d: numeric group %s inside a group of its name", t.at, name)
		}
		if chain := chainBack(toks, k); len(chain) > 0 {
			for _, n := range chain {
				used[n] = true
			}
			out = append(out, Site{Group: name, Chain: chain})
		}
	}
	if i := slices.Index(used, false); i >= 0 {
		return nil, fmt.Errorf("slot %d is in no site's chain", i)
	}
	return out, nil
}

// inOwnName reports a named group opening at toks[k] inside a group of its
// own name.
func inOwnName(toks []tok, k int) bool {
	for p := toks[k].parent; p >= 0; p = toks[p].parent {
		if toks[p].groupName() == toks[k].groupName() {
			return true
		}
	}
	return false
}

// chainBack reads the slot chain of the group opening at toks[k] back from
// it. It steps over the opening of a group whose first branch starts there
// and over the end of a group of one branch that is no assertion and that
// no quantifier follows; a slot right before joins the chain.
func chainBack(toks []tok, k int) []int {
	var chain []int
	for j := k - 1; j >= 0; j-- {
		t := &toks[j]
		switch {
		case t.open && !t.look && !strings.HasPrefix(t.text, "(?<"):
		case t.text == ")" && !toks[t.pair].look && !toks[t.pair].alt && (j+1 == len(toks) || !toks[j+1].quant):
		case t.text == string(slotClose):
			chain = append(chain, t.slot)
			j = t.pair
		default:
			return chain
		}
	}
	return chain
}

// tok is one lexical token of a pattern and its place in the group tree.
type tok struct {
	text    string
	class   []member // a class's members
	writes  []rune   // the marker runes ('-', '[', '#', '~') it names as literals
	at      int      // byte offset
	min     int      // a quantifier's least count
	pair    int      // a group edge's or a slot delimiter's other one
	parent  int      // the opening of the innermost group holding it, -1 at the top
	slot    int      // the slot holding it, a delimiter's own; -1 outside every slot
	open    bool     // a group opening
	look    bool     // an assertion's opening
	inLook  bool     // inside an assertion
	alt     bool     // an opening whose group has more than one branch
	negated bool     // a negated class
	quant   bool     // a quantifier
}

// groupName is a named group opening's name, or "".
func (t *tok) groupName() string {
	if !t.open || t.look || !strings.HasPrefix(t.text, "(?<") {
		return ""
	}
	return t.text[3 : len(t.text)-1]
}

// member is one class member: the runes lo to hi, or a shorthand class
// (d, D, w, W, s, S) when short is set.
type member struct {
	lo, hi rune
	short  byte
}

func (m member) letter() bool {
	return m.short == 0 && isLetter(m.lo) && isLetter(m.hi) && (m.lo|0x20 == m.lo) == (m.hi|0x20 == m.hi)
}

// checkSlot checks the slot between toks[open] and toks[end] and returns the
// marker runes it writes. A slot sits in one branch, outside every
// assertion. Besides groups, alternations inside them, quantifiers and
// assertions (which consume nothing and are not read), it holds only marker
// atoms; a \W outside a class sits beside a letter of its branch, and a slot
// holding \W writes no [, # or ~, so a rune \W took never decides. It holds
// a letter or writes a marker rune or dash, else it decides nothing.
func checkSlot(toks []tok, open, end int) (string, error) {
	o := &toks[open]
	switch {
	case o.inLook:
		return "", errors.New("sits inside an assertion")
	case toks[end].parent != o.parent:
		return "", errors.New("crosses a group edge")
	}
	var spells []rune
	letter, generic := false, false
	for k := open + 1; k < end; k++ {
		t := &toks[k]
		consuming, err := t.inSlot(o.parent)
		if err != nil {
			return "", err
		}
		if !consuming {
			continue
		}
		if err := t.slotAtom(toks, k); err != nil {
			return "", err
		}
		spells = append(spells, t.writes...)
		letter = letter || t.letters(false)
		generic = generic || t.generic()
	}
	switch {
	case generic && strings.ContainsAny(string(spells), "[#~"):
		return "", errors.New(`holds \W and writes a marker rune \W can take`)
	case !letter && len(spells) == 0:
		return "", errors.New("holds no letter and writes no marker rune or dash")
	}
	slices.Sort(spells)
	return string(slices.Compact(spells)), nil
}

// inSlot reports whether a token of a slot in the group opening at parent
// is a consuming atom to check: no group edge, alternation inside a group,
// quantifier or token inside an assertion.
func (t *tok) inSlot(parent int) (bool, error) {
	switch {
	case t.text == "|" && t.parent == parent:
		return false, errors.New("holds an alternation at its own level")
	case t.inLook:
		return false, nil
	case t.open && !t.look && t.text != "(?:" && t.text != "(" && t.text != "(?>":
		return false, fmt.Errorf("holds the group %s", t.text)
	}
	return !t.open && !t.quant && t.text != ")" && t.text != "|", nil
}

// generic reports \W or a class holding it, which can take any marker rune.
func (t *tok) generic() bool {
	return t.text == `\W` || slices.ContainsFunc(t.class, func(m member) bool { return m.short == 'W' })
}

// slotAtom checks one consuming token of a slot, toks[k].
func (t *tok) slotAtom(toks []tok, k int) error {
	switch {
	case !t.atom():
		return fmt.Errorf("holds %s", t.text)
	case t.text == `\W` && !besideLetter(toks, k):
		return errors.New(`holds a \W with no letter of its branch beside it`)
	}
	return nil
}

// besideLetter reports whether the \W at toks[k] sits beside a letter its
// branch always consumes: a letter, or a group whose every branch is
// letters, right before it, or a letter or letters-only class right after it
// that no optional quantifier follows.
func besideLetter(toks []tok, k int) bool {
	if toks[k-1].letter() || letterGroupBefore(toks, k) {
		return true
	}
	j := k + 1
	if toks[j].quant {
		j++
	}
	return toks[j].letters(true) && !toks[j+1].optional()
}

// letterGroupBefore reports a group ending right before toks[k] whose every
// branch is one or more letter literals, as (?:Part|Vol) before \W.
func letterGroupBefore(toks []tok, k int) bool {
	if toks[k-1].text != ")" || toks[toks[k-1].pair].look {
		return false
	}
	empty := true // the branch read so far holds no letter
	for j := toks[k-1].pair + 1; j < k-1; j++ {
		switch {
		case toks[j].text == "|" && !empty:
			empty = true
		case toks[j].letter():
			empty = false
		default:
			return false
		}
	}
	return !empty
}

// optional reports a quantifier that allows zero repetitions.
func (t *tok) optional() bool { return t.quant && t.min == 0 }

// atom reports a token a slot may hold: a marker atom, an escape of one
// that is no letter, \s or \W, or a class of them.
func (t *tok) atom() bool {
	switch {
	case t.class != nil:
		return !t.negated && !slices.ContainsFunc(t.class, func(m member) bool {
			switch {
			case m.short != 0:
				return m.short != 's' && m.short != 'W'
			case m.lo != m.hi:
				return !m.letter()
			}
			return !markerAtom(m.lo)
		})
	case t.text == `\s` || t.text == `\W`:
		return true
	case len(t.text) == 2 && t.text[0] == '\\':
		return markerAtom(rune(t.text[1])) && !isLetter(rune(t.text[1]))
	}
	return len(t.text) == 1 && t.text != "." && markerAtom(rune(t.text[0]))
}

// letter reports a letter literal.
func (t *tok) letter() bool { return len(t.text) == 1 && isLetter(rune(t.text[0])) }

// letters reports a letter literal or a class with a letter member; with
// only set, a class whose every member is a letter or a range of them.
func (t *tok) letters(only bool) bool {
	if t.class == nil {
		return t.letter()
	}
	if t.negated {
		return false
	}
	if only {
		return !slices.ContainsFunc(t.class, func(m member) bool { return !m.letter() })
	}
	return slices.ContainsFunc(t.class, member.letter)
}

// isLetter reports an ASCII letter.
func isLetter(r rune) bool { return 'a' <= r|0x20 && r|0x20 <= 'z' }

func markerAtom(r rune) bool {
	return isLetter(r) || strings.ContainsRune("-[]#~_.() ", r)
}

// scan splits a pattern into tokens: escapes, classes, group openings, ),
// |, quantifiers, and single runes. It refuses every token it does not
// model; the order .NET requires of them is the generator's compile to
// check.
func scan(s string) ([]tok, error) {
	var out []tok
	for i := 0; i < len(s); {
		t, err := scanTok(s, i)
		if err != nil {
			return nil, fmt.Errorf("byte %d: %w", i, err)
		}
		i += len(t.text)
		out = append(out, t)
	}
	return out, nil
}

func scanTok(s string, i int) (tok, error) {
	r, size := utf8.DecodeRuneInString(s[i:])
	switch r {
	case '\\':
		text, lit, err := regexEscape(s[i:], false)
		t := tok{at: i, text: text}
		if !shorthand(text) && strings.ContainsRune(`-[#~`, lit) {
			t.writes = []rune{lit}
		}
		return t, err
	case '[':
		return scanClass(s, i)
	case '(':
		opening, err := groupOpening(s[i:])
		look := slices.Contains([]string{"(?=", "(?!", "(?<=", "(?<!"}, opening)
		return tok{at: i, text: opening, open: true, look: look}, err
	}
	if n, lo, err := quantifier(s[i:]); err != nil || n > 0 {
		return tok{at: i, text: s[i : i+n], quant: true, min: lo}, err
	}
	t := tok{at: i, text: s[i : i+size]}
	if strings.ContainsRune(`-#~`, r) {
		t.writes = []rune{r}
	}
	return t, nil
}

// regexEscape reads the escape at s[0] and, for an escape of one rune, that rune:
// a shorthand class \d \D \w \W \s \S, \b or \B outside a class, \k<name>
// outside a class, \uXXXX, or a backslash and an ASCII punctuation rune
// other than _. Anything else is refused: a numbered backreference, \x, \p,
// a control or octal escape, \b in a class (a backspace there).
func regexEscape(s string, inClass bool) (text string, lit rune, err error) {
	if len(s) < 2 {
		return s, 0, errors.New("trailing \\")
	}
	c := s[1]
	switch {
	case shorthand(s[:2]), !inClass && (c == 'b' || c == 'B'):
		return s[:2], 0, nil
	case c >= '0' && c <= '9':
		return s[:2], 0, fmt.Errorf(`numbered backreference %s`, s[:2])
	case c == 'k' && !inClass:
		text, err = backreference(s)
		return text, 0, err
	case c == 'u':
		return unicodeEscape(s)
	case punctuation(c):
		return s[:2], rune(c), nil
	}
	_, n := utf8.DecodeRuneInString(s[1:])
	return s[:1+n], 0, fmt.Errorf("unsupported escape %s", s[:1+n])
}

// shorthand reports a shorthand class escape: \d \D \w \W \s \S.
func shorthand(text string) bool {
	return len(text) == 2 && text[0] == '\\' && strings.IndexByte("dDwWsS", text[1]) >= 0
}

// unicodeEscape reads the \uXXXX at s[0]. A surrogate is refused: .NET reads
// it as half of a UTF-16 pair, which a Go rune cannot hold.
func unicodeEscape(s string) (text string, lit rune, err error) {
	if len(s) < 6 || strings.Trim(s[2:6], "0123456789abcdefABCDEF") != "" {
		return s[:2], 0, errors.New(`\u takes four hex digits`)
	}
	n, _ := strconv.ParseUint(s[2:6], 16, 16)
	if 0xD800 <= n && n <= 0xDFFF {
		return s[:6], 0, fmt.Errorf("a surrogate escape %s", s[:6])
	}
	return s[:6], rune(n), nil
}

// punctuation reports an ASCII punctuation byte other than _: the runes a
// backslash makes literal.
func punctuation(c byte) bool {
	return c > ' ' && c < 0x7f && c != '_' && !isNameRune(rune(c))
}

// backreference reads the \k<name> at s[0]; a number for a name is a
// numbered backreference.
func backreference(s string) (string, error) {
	end := strings.IndexByte(s, '>')
	if !strings.HasPrefix(s, `\k<`) || end < 4 {
		return s[:2], errors.New(`unsupported \k`)
	}
	ref, name := s[:end+1], s[3:end]
	switch {
	case strings.Trim(name, "0123456789") == "":
		return ref, fmt.Errorf("numbered backreference %s", ref)
	case !isLetter(rune(name[0])) || strings.TrimFunc(name, isNameRune) != "":
		return ref, fmt.Errorf("unsupported %s", ref)
	}
	return ref, nil
}

// scanClass reads the class at s[i]. As in .NET, a ] right after [ or [^ is
// a member, and a - is a range only between two runes, never after a
// shorthand class or before the closing ]. A [ inside (a subtraction, or a
// rune .NET reads apart) is refused.
func scanClass(s string, i int) (tok, error) {
	t := tok{at: i, negated: strings.HasPrefix(s[i+1:], "^")}
	j := i + 1
	if t.negated {
		j++
	}
	for first := true; ; first = false {
		if j >= len(s) {
			return tok{}, errors.New("unclosed [")
		}
		if s[j] == ']' && !first {
			break
		}
		m, n, err := classRange(s[j:])
		if err != nil {
			return tok{}, err
		}
		j += n
		t.class = append(t.class, m)
	}
	t.text = s[i : j+1]
	for _, m := range t.class {
		if !t.negated && m.short == 0 && m.lo == m.hi && strings.ContainsRune(`-[#~`, m.lo) {
			t.writes = append(t.writes, m.lo)
		}
	}
	return t, nil
}

// classRange reads a member and the range it starts. As in .NET, a
// shorthand class or an escaped - starts no range; ending one, either is
// refused (.NET refuses the first, and its versions differ on the second).
func classRange(s string) (member, int, error) {
	m, n, err := classMember(s)
	if err != nil || m.short != 0 || s[:n] == `\-` || n+1 >= len(s) || s[n] != '-' || s[n+1] == ']' {
		return m, n, err
	}
	hi, k, err := classMember(s[n+1:])
	switch {
	case err != nil:
		return member{}, 0, err
	case hi.short != 0 || s[n+1:n+1+k] == `\-`:
		return member{}, 0, errors.New(`a shorthand class or \- ends a range`)
	case hi.lo < m.lo:
		return member{}, 0, errors.New("a reversed range")
	}
	m.hi = hi.lo
	return m, n + 1 + k, nil
}

// classMember reads one member. A rune outside the BMP is refused: .NET
// reads it as two members, one per UTF-16 unit.
func classMember(s string) (member, int, error) {
	switch s[0] {
	case '\\':
		text, lit, err := regexEscape(s, true)
		switch {
		case err != nil:
			return member{}, 0, err
		case shorthand(text):
			return member{short: text[1]}, len(text), nil
		}
		return member{lo: lit, hi: lit}, len(text), nil
	case '[':
		return member{}, 0, errors.New("a [ inside a class")
	}
	r, n := utf8.DecodeRuneInString(s)
	if r > 0xFFFF {
		return member{}, 0, fmt.Errorf("a rune outside the BMP in a class: %c", r)
	}
	return member{lo: r, hi: r}, n, nil
}

// groupOpening reads the group opening at s[0]: one of the constructs the
// sets use. Anything else after (? is an error (an inline option, a
// conditional, a comment, a balancing group, a numbered group).
func groupOpening(s string) (string, error) {
	for _, p := range []string{"(?:", "(?=", "(?!", "(?<=", "(?<!", "(?>"} {
		if strings.HasPrefix(s, p) {
			return p, nil
		}
	}
	if !strings.HasPrefix(s, "(?") {
		return "(", nil
	}
	end := strings.IndexByte(s, '>')
	switch {
	case !strings.HasPrefix(s, "(?<") || end < 4 || strings.TrimFunc(s[3:end], isNameRune) != "" || !isLetter(rune(s[3])) && s[3] != '_':
		return "", errors.New("unsupported (? construct")
	case s[3] == '_':
		return "", errors.New("a donor group name starts with _")
	}
	return s[:end+1], nil
}

// quantifier is the length and least count of the quantifier at the start
// of s, lazy ? included, or 0 when s does not start with one: a { that
// starts no {n}, {n,} or {n,m} is a literal in .NET. As in .NET, a count
// past Int32 and an {n,m} with m below n are refused.
func quantifier(s string) (n, least int, err error) {
	switch s[0] {
	case '?', '*':
		n = 1
	case '+':
		n, least = 1, 1
	case '{':
		end := strings.IndexByte(s, '}')
		if end < 0 {
			return 0, 0, nil
		}
		lo, hi, _ := strings.Cut(s[1:end], ",")
		if !isDigits(lo) || hi != "" && !isDigits(hi) {
			return 0, 0, nil
		}
		if hi == "" {
			hi = lo
		}
		l, errLo := strconv.ParseInt(lo, 10, 32)
		h, errHi := strconv.ParseInt(hi, 10, 32)
		switch {
		case errLo != nil || errHi != nil:
			return 0, 0, fmt.Errorf("a count past Int32 in %s", s[:end+1])
		case h < l:
			return 0, 0, fmt.Errorf("a reversed count in %s", s[:end+1])
		}
		n, least = end+1, int(l)
	default:
		return 0, 0, nil
	}
	if n < len(s) && s[n] == '?' {
		n++
	}
	return n, least, nil
}

// isDigits reports a non-empty run of ASCII digits.
func isDigits(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }
