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
	Sites   string   // each numeric group occurrence with a slot before it, in pattern order: "group:3,1 ..."
	Spells  []string // per slot N, the marker runes it writes as literals: '-', '[', '#', '~'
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

// Mark turns an annotated pattern into its marked pattern and site chains
// for the numeric groups in numbers. It scans the donor pattern (the
// annotated one without « and ») and refuses a slot edge inside a donor
// token (a class, an escape, a quantifier); a slot that crosses a group
// boundary or an alternation, takes or splits a quantifier, holds anything
// but marker atoms (checkSlot), or is in no site's chain; and, anywhere, a
// numbered backreference, an inline option or other unknown (? construct,
// or a donor group name starting with _.
func Mark(annotated string, numbers []string) (Marked, error) {
	plain, edges, err := stripSlots(annotated)
	if err != nil {
		return Marked{}, err
	}
	donor, err := scan(plain)
	if err != nil {
		return Marked{}, err
	}
	for _, t := range donor {
		switch {
		case strings.HasPrefix(t.text, "(?<_"):
			return Marked{}, fmt.Errorf("byte %d: a donor group name starts with _", t.at)
		case len(t.text) == 2 && t.text[0] == '\\' && t.text[1] >= '1' && t.text[1] <= '9':
			return Marked{}, fmt.Errorf("byte %d: numbered backreference %s", t.at, t.text)
		}
	}
	toks, err := withSlots(donor, edges, len(plain))
	if err != nil {
		return Marked{}, err
	}
	out, err := wrapSlots(toks)
	if err != nil {
		return Marked{}, err
	}
	out.Sites, err = sites(toks, numbers, len(out.Spells))
	return out, err
}

// wrapSlots writes the marked pattern and checks each slot.
func wrapSlots(toks []tok) (Marked, error) {
	var out Marked
	var b strings.Builder
	open := -1
	for k, t := range toks {
		next := k+1 < len(toks) && toks[k+1].quant
		switch t.text {
		case string(slotOpen):
			if next {
				return Marked{}, fmt.Errorf("byte %d: slot starts with a quantifier", t.at)
			}
			open = k
			fmt.Fprintf(&b, "(?<_m%d>", len(out.Spells))
		case string(slotClose):
			spells, err := checkSlot(toks[open+1 : k])
			if err != nil {
				return Marked{}, fmt.Errorf("slot %d: %w", len(out.Spells), err)
			}
			if next {
				return Marked{}, fmt.Errorf("slot %d: a quantifier follows it", len(out.Spells))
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

// sites lists each numeric group occurrence with a non-empty chain as
// "group:slot,slot", nearest slot first, and fails on a slot in no chain.
func sites(toks []tok, numbers []string, slots int) (string, error) {
	used := make([]bool, slots)
	var out []string
	for k, t := range toks {
		name, ok := strings.CutPrefix(t.text, "(?<")
		name, ok2 := strings.CutSuffix(name, ">")
		if !ok || !ok2 || !slices.Contains(numbers, name) {
			continue
		}
		chain := chainBack(toks, k)
		if len(chain) == 0 {
			continue
		}
		nums := make([]string, len(chain))
		for i, n := range chain {
			used[n] = true
			nums[i] = strconv.Itoa(n)
		}
		out = append(out, name+":"+strings.Join(nums, ","))
	}
	if i := slices.Index(used, false); i >= 0 {
		return "", fmt.Errorf("slot %d is in no site's chain", i)
	}
	return strings.Join(out, " "), nil
}

// chainBack reads the slot chain of the group opening at toks[k] back from
// it: gap tokens ((?:, (, (?> and a ) that no quantifier follows) are
// stepped over, and a slot right before joins the chain.
func chainBack(toks []tok, k int) []int {
	var chain []int
	for j := k - 1; j >= 0; j-- {
		if toks[j].gap(toks, j) {
			continue
		}
		if toks[j].text != string(slotClose) {
			break
		}
		chain = append(chain, slotNumber(toks, j))
		for toks[j].text != string(slotOpen) {
			j--
		}
	}
	return chain
}

// slotNumber is the number of the slot whose » is toks[j].
func slotNumber(toks []tok, j int) int {
	n := 0
	for _, t := range toks[:j] {
		if t.text == string(slotClose) {
			n++
		}
	}
	return n
}

// tok is one lexical token of a pattern.
type tok struct {
	text    string
	writes  []rune // the marker runes ('-', '[', '#', '~') it writes as a literal
	at      int    // byte offset
	open    bool   // a group opening
	look    bool   // an assertion's opening
	negated bool   // a negated class
	quant   bool   // a quantifier
}

// checkSlot checks a slot's tokens and returns the marker runes it writes.
// Outside an assertion (which consumes nothing and is not read) a slot holds
// only marker atoms: ASCII letters, the marker runes - [ # ~, the separator
// runes _ . ( ) and space, \s and \W, and classes of those; groups,
// alternations inside a group, and quantifiers. A \W outside a class sits
// beside a letter of its branch (\W[ex], Part\W?), and a class holding \W
// writes no marker rune but -, so a rune \W took never decides. A slot holds
// a letter or writes a marker rune or dash, else it could decide nothing.
func checkSlot(toks []tok) (string, error) {
	var groups slotGroups
	var spells []rune
	letter := false
	for k, t := range toks {
		consuming, err := groups.step(t)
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
		letter = letter || t.letters()
	}
	switch {
	case len(groups) != 0:
		return "", errors.New("leaves a group open")
	case !letter && len(spells) == 0:
		return "", errors.New("holds no letter and writes no marker rune or dash")
	}
	slices.Sort(spells)
	return string(slices.Compact(spells)), nil
}

// slotGroups is the groups open in a slot: per group, whether it is an
// assertion.
type slotGroups []bool

// step takes a slot's next token and reports whether it is a consuming atom
// to check: not a group edge, an alternation, a quantifier, or a token
// inside an assertion.
func (g *slotGroups) step(t tok) (bool, error) {
	inLook := slices.Contains(*g, true)
	switch {
	case t.open:
		if !inLook && !t.look && t.text != "(?:" && t.text != "(" && t.text != "(?>" {
			return false, fmt.Errorf("holds the group %s", t.text)
		}
		*g = append(*g, t.look)
	case t.text == ")":
		if len(*g) == 0 {
			return false, errors.New("closes a group it did not open")
		}
		*g = (*g)[:len(*g)-1]
	case t.text == "|" && len(*g) == 0:
		return false, errors.New("holds an alternation at its own level")
	case inLook, t.quant, t.text == "|":
	default:
		return true, nil
	}
	return false, nil
}

// slotAtom checks one consuming token of a slot, toks[k].
func (t tok) slotAtom(toks []tok, k int) error {
	switch {
	case !t.atom():
		return fmt.Errorf("holds %s", t.text)
	case t.text == `\W` && !besideLetter(toks, k):
		return errors.New(`holds a \W with no letter of its branch beside it`)
	case strings.Contains(t.text, `\W`) && strings.ContainsAny(string(t.writes), "[#~"):
		return fmt.Errorf(`holds %s, whose \W can take a marker rune it writes`, t.text)
	}
	return nil
}

// besideLetter reports whether the \W at toks[k] sits beside a letter of
// its branch: a letter, or a group of letters only, right before it, or a
// letter or letter class right after it that no optional quantifier follows.
func besideLetter(toks []tok, k int) bool {
	if k > 0 && (isLetter(toks[k-1].text) || letterGroupBefore(toks, k)) {
		return true
	}
	j := k + 1
	if j < len(toks) && toks[j].quant {
		j++
	}
	return j < len(toks) && toks[j].letters() && (j+1 >= len(toks) || !optional(toks[j+1]))
}

// letterGroupBefore reports a group of letter literals and | ending right
// before toks[k], as (?:Part|Vol) before \W.
func letterGroupBefore(toks []tok, k int) bool {
	if toks[k-1].text != ")" {
		return false
	}
	for j := k - 2; j >= 0; j-- {
		switch {
		case toks[j].open:
			return j < k-2 && !toks[j].look
		case !isLetter(toks[j].text) && toks[j].text != "|":
			return false
		}
	}
	return false
}

// optional reports a quantifier that allows zero repetitions.
func optional(t tok) bool {
	return t.quant && (t.text[0] == '?' || t.text[0] == '*' || strings.HasPrefix(t.text, "{0"))
}

// gap reports a token a chain steps over: a group opening that is not an
// assertion or a named group, or a ) that no quantifier follows.
func (t tok) gap(toks []tok, j int) bool {
	switch {
	case t.open:
		return !t.look && !strings.HasPrefix(t.text, "(?<")
	case t.text == ")":
		return j+1 >= len(toks) || !toks[j+1].quant
	}
	return false
}

// atom reports a token a slot may hold: a marker atom, an escape of one
// that is no letter, \s or \W, or a class of them.
func (t tok) atom() bool {
	switch {
	case t.text[0] == '[':
		return !t.negated && classAtoms(t.text)
	case t.text == `\s` || t.text == `\W`:
		return true
	case len(t.text) == 2 && t.text[0] == '\\':
		return markerAtom(rune(t.text[1])) && !isLetter(t.text[1:])
	}
	return len(t.text) == 1 && t.text != "." && markerAtom(rune(t.text[0]))
}

// letters reports a letter literal or a class with a letter member.
func (t tok) letters() bool {
	if t.text[0] != '[' {
		return isLetter(t.text)
	}
	rs := []rune(t.text[1 : len(t.text)-1])
	for k := 0; k < len(rs); k++ {
		if rs[k] == '\\' {
			k++
			continue
		}
		if isLetter(string(rs[k])) {
			return true
		}
	}
	return false
}

// isLetter reports a one-rune ASCII letter.
func isLetter(s string) bool {
	return len(s) == 1 && ('a' <= s[0]|0x20 && s[0]|0x20 <= 'z')
}

func markerAtom(r rune) bool {
	return isLetter(string(r)) || strings.ContainsRune("-[]#~_.() ", r)
}

// classAtoms reports a class whose members are marker atoms, \s, \W, an
// escaped marker rune, or a range of letters.
func classAtoms(class string) bool {
	rs := []rune(class[1 : len(class)-1])
	for k := 0; k < len(rs); k++ {
		switch {
		case rs[k] == '\\' && k+1 < len(rs):
			k++
			if rs[k] != 's' && rs[k] != 'W' && (!markerAtom(rs[k]) || isLetter(string(rs[k]))) {
				return false
			}
		case k+2 < len(rs) && rs[k+1] == '-':
			if !isLetter(string(rs[k])) || !isLetter(string(rs[k+2])) || rs[k]|0x20 > rs[k+2]|0x20 {
				return false
			}
			k += 2
		case !markerAtom(rs[k]):
			return false
		}
	}
	return true
}

// scan splits a pattern into tokens: escapes, classes, group openings, ),
// |, quantifiers, and single runes.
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

// scanTok reads the token at s[i].
func scanTok(s string, i int) (tok, error) {
	r, size := utf8.DecodeRuneInString(s[i:])
	switch {
	case r == '\\':
		return scanEscape(s, i)
	case r == '[':
		return scanClass(s, i)
	case r == '(':
		opening, err := groupOpening(s[i:])
		look := slices.Contains([]string{"(?=", "(?!", "(?<=", "(?<!"}, opening)
		return tok{at: i, text: opening, open: true, look: look}, err
	case quantifierStart(s[i:]):
		n := max(size, quantifierLen(s[i:]))
		if i+n < len(s) && s[i+n] == '?' {
			n++
		}
		return tok{at: i, text: s[i : i+n], quant: true}, nil
	}
	t := tok{at: i, text: s[i : i+size]}
	if strings.ContainsRune(`-#~`, r) {
		t.writes = []rune{r}
	}
	return t, nil
}

// scanEscape reads the escape at s[i].
func scanEscape(s string, i int) (tok, error) {
	n, err := escapeSize(s[i:])
	t := tok{at: i, text: s[i : i+n]}
	if n == 2 && strings.ContainsRune(`-[#~`, rune(t.text[1])) {
		t.writes = []rune{rune(t.text[1])}
	}
	return t, err
}

// scanClass reads the class at s[i].
func scanClass(s string, i int) (tok, error) {
	n, err := classSize(s[i:])
	if err != nil {
		return tok{}, err
	}
	t := tok{at: i, text: s[i : i+n]}
	t.negated = strings.HasPrefix(t.text, "[^")
	t.writes = classWrites(t.text)
	return t, nil
}

// quantifierStart reports a quantifier at the start of s.
func quantifierStart(s string) bool {
	return strings.ContainsRune("*+?", rune(s[0])) || quantifierLen(s) > 0
}

// groupOpening reads the group opening at s[0]: one of the constructs the
// sets use. Anything else after (? is an error (an inline option, a
// conditional, a comment, a balancing group).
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
	if strings.HasPrefix(s, "(?<") && end > 3 && strings.TrimFunc(s[3:end], isNameRune) == "" {
		return s[:end+1], nil
	}
	return "", errors.New("unsupported (? construct")
}

// escapeSize is the length of the escape at s[0]: \uXXXX, \k<name>, or a
// backslash and one rune.
func escapeSize(s string) (int, error) {
	switch {
	case strings.HasPrefix(s, `\u`):
		if len(s) < 6 {
			return 0, errors.New(`short \u`)
		}
		return 6, nil
	case strings.HasPrefix(s, `\k<`):
		end := strings.IndexByte(s, '>')
		if end < 0 {
			return 0, errors.New(`unclosed \k<`)
		}
		return end + 1, nil
	}
	_, n := utf8.DecodeRuneInString(s[1:])
	if n == 0 {
		return 0, errors.New("trailing \\")
	}
	return 1 + n, nil
}

// classSize is the length of the class at s[0]; a ] right after [ or [^ is
// a member, as in .NET.
func classSize(s string) (int, error) {
	i := 1
	if strings.HasPrefix(s[i:], "^") {
		i++
	}
	for first := true; i < len(s); first = false {
		switch {
		case s[i] == ']' && !first:
			return i + 1, nil
		case s[i] == '\\':
			n, err := escapeSize(s[i:])
			if err != nil {
				return 0, err
			}
			i += n
		default:
			_, n := utf8.DecodeRuneInString(s[i:])
			i += n
		}
	}
	return 0, errors.New("unclosed [")
}

// classWrites returns the marker runes a class names as members: '[', '#',
// '~', and '-' when it stands first, last or escaped rather than between two
// members of a range.
func classWrites(class string) []rune {
	var out []rune
	rs := []rune(strings.TrimPrefix(class[1:len(class)-1], "^"))
	for k := 0; k < len(rs); k++ {
		r := rs[k]
		if r == '\\' && k+1 < len(rs) {
			k++
			if strings.ContainsRune(`-[#~`, rs[k]) {
				out = append(out, rs[k])
			}
			continue
		}
		switch {
		case r == '-' && (k == 0 || k == len(rs)-1):
			out = append(out, r)
		case r == '[' || r == '#' || r == '~':
			out = append(out, r)
		}
	}
	return out
}

// quantifierLen is the length of the {n}, {n,} or {n,m} at the start of s,
// or 0 when s does not start with one (.NET then reads { as a literal).
func quantifierLen(s string) int {
	end := strings.IndexByte(s, '}')
	if !strings.HasPrefix(s, "{") || end < 2 {
		return 0
	}
	lo, hi, _ := strings.Cut(s[1:end], ",")
	if lo == "" || strings.Trim(lo, "0123456789") != "" || strings.Trim(hi, "0123456789") != "" {
		return 0
	}
	return end + 1
}
