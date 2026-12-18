package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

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

// head resolves branch to its commit. git/ref/ answers one exact ref, where
// commits/ also takes a tag or a SHA prefix:
// https://docs.github.com/en/rest/git/refs#get-a-reference
func (u *upstream) head(ctx context.Context, repo, branch string) (string, error) {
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

// csSymbol is one C# declaration's imported content.
type csSymbol struct {
	pattern     string
	options     []string
	replacement string
	values      []string
	members     []enumMember
}

type enumMember struct {
	name  string
	value int
}

// The manifest's symbol kinds.
const (
	kindRegex   = "regex"
	kindReplace = "replace"
	kindList    = "list"
	kindEnum    = "enum"
)

// declTypes are the C# declarations each manifest kind reads.
var declTypes = map[string][]string{
	kindRegex:   {"Regex"},
	kindReplace: {"RegexReplace"},
	kindList:    {"HashSet<string>", "Dictionary<string,"},
	kindEnum:    {"enum"},
}

// extractSymbol reads symbol's declaration from a C# file. A symbol absent,
// or declared with another type, is "renamed or removed". A regex or list
// declaration ends at its semicolon, so nothing after it goes unread.
func extractSymbol(src []byte, symbol, kind string) (csSymbol, error) {
	toks, err := lexCSharp(string(src))
	if err != nil {
		return csSymbol{}, err
	}
	at, err := findDecl(toks, symbol, declTypes[kind])
	if err != nil {
		return csSymbol{}, err
	}
	r := &tokReader{toks: toks, pos: at}
	typ := toks[at-2].text
	var sym csSymbol
	switch kind {
	case kindRegex, kindReplace:
		sym, err = r.regexDecl(typ, kind == kindReplace)
	case kindList:
		sym, err = r.listDecl(typ)
	default:
		return r.enumDecl()
	}
	if err == nil {
		err = r.expect(";")
	}
	if err != nil {
		return csSymbol{}, err
	}
	return sym, nil
}

var (
	errRenamed  = errors.New("renamed or removed")
	errDeclared = errors.New("declared more than once")
)

type tokKind uint8

// The token kinds. The zero kind is the kind of the token a reader gets past
// the last one, so that token matches no kind a reader asks for.
const (
	_ tokKind = iota
	tokIdent
	tokString
	tokInterp // an interpolated string, as written; no imported text is one
	tokPunct
)

// csToken is one token; start and end are its byte offsets in the source.
type csToken struct {
	text       string
	kind       tokKind
	start, end int
}

func (t csToken) is(k tokKind, text string) bool { return t.kind == k && t.text == text }

// lexCSharp splits C# source into identifiers (dots and generic arguments
// joined, so HashSet<string> is one token), decoded strings and punctuation,
// dropping whitespace and comments.
func lexCSharp(src string) ([]csToken, error) {
	toks, _, _, err := lexSpans(src)
	return toks, err
}

// lexSpans is lexCSharp that also returns the byte spans of the comments and
// of the character literals it drops.
func lexSpans(src string) (toks []csToken, comments, chars [][2]int, err error) {
	for i := 0; i < len(src); {
		n, tok, err := lexOne(src[i:])
		if err != nil {
			return nil, nil, nil, err
		}
		switch {
		case tok != nil:
			tok.start, tok.end = i, i+n
			toks = append(toks, *tok)
		case strings.HasPrefix(src[i:], "//") || strings.HasPrefix(src[i:], "/*"):
			comments = append(comments, [2]int{i, i + n})
		case src[i] == '\'':
			chars = append(chars, [2]int{i, i + n})
		}
		i += n
	}
	return toks, comments, chars, nil
}

// lexOne reads the token at the start of s, or skips one space, comment or
// character literal; it returns the bytes consumed.
func lexOne(s string) (int, *csToken, error) {
	if n, ok, err := skipOne(s); ok {
		return n, nil, err
	}
	switch {
	case strings.HasPrefix(s, `"""`), strings.HasPrefix(s, `$"""`), strings.HasPrefix(s, "$$"):
		return 0, nil, errors.New("raw string literals are not read")
	case strings.HasPrefix(s, `$"`), strings.HasPrefix(s, `$@"`), strings.HasPrefix(s, `@$"`):
		verbatim := !strings.HasPrefix(s, `$"`)
		n, err := interpolatedString(s, strings.IndexByte(s, '"')+1, verbatim)
		return n, &csToken{kind: tokInterp, text: s[:n]}, err
	case s[0] == '#' && conditional(s[1:]):
		return 0, nil, errors.New("conditional compilation is not read")
	case strings.HasPrefix(s, `@"`):
		str, n, err := verbatimString(s)
		return n, &csToken{kind: tokString, text: str}, err
	case s[0] == '"':
		str, n, err := regularString(s)
		return n, &csToken{kind: tokString, text: str}, err
	}
	if n := identLen(s); n > 0 {
		return n, &csToken{kind: tokIdent, text: s[:n]}, nil
	}
	return 1, &csToken{kind: tokPunct, text: s[:1]}, nil
}

// skipOne reports whether s starts with a space, a comment or a character
// literal, and how many bytes it takes.
func skipOne(s string) (n int, ok bool, err error) {
	switch {
	case isSpace(s[0]):
		return 1, true, nil
	case strings.HasPrefix(s, "//"):
		if end := strings.IndexByte(s, '\n'); end >= 0 {
			return end, true, nil
		}
		return len(s), true, nil
	case strings.HasPrefix(s, "/*"):
		end := strings.Index(s[2:], "*/")
		if end < 0 {
			return 0, true, errors.New("unterminated comment")
		}
		return end + 4, true, nil
	case s[0] == '\'':
		off := 1
		if strings.HasPrefix(s[1:], `\`) {
			off = 3
		}
		end := strings.IndexByte(s[min(off, len(s)):], '\'')
		if end < 0 {
			return 0, true, errors.New("unterminated character literal")
		}
		return off + end + 1, true, nil
	}
	return 0, false, nil
}

func identLen(s string) int {
	n := 0
	for n < len(s) {
		r, w := utf8.DecodeRuneInString(s[n:])
		if r != '_' && r != '.' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			break
		}
		n += w
	}
	if n > 0 && n < len(s) && s[n] == '<' {
		if end := strings.IndexByte(s[n:], '>'); end > 0 && !strings.ContainsAny(s[n:n+end], "();{}\"") {
			n += end + 1
		}
	}
	return n
}

// conditional reports whether the directive after a "#" is #if, #elif,
// #else or #endif.
func conditional(s string) bool {
	s = strings.TrimLeft(s, " \t")
	return slices.Contains([]string{"if", "elif", "else", "endif"}, s[:identLen(s)])
}

// interpolatedString returns the length of the interpolated string at the
// start of s, whose text starts at i; a verbatim one doubles its quotes. Its
// holes are lexed as code, so no string or character in one ends it.
func interpolatedString(s string, i int, verbatim bool) (int, error) {
	for i < len(s) {
		switch {
		case verbatim && strings.HasPrefix(s[i:], `""`), !verbatim && s[i] == '\\', strings.HasPrefix(s[i:], "{{"):
			i += 2
		case s[i] == '"':
			return i + 1, nil
		case !verbatim && s[i] == '\n':
			return 0, errors.New("newline in string")
		case s[i] == '{':
			n, err := hole(s[i+1:])
			if err != nil {
				return 0, err
			}
			i += n + 1
		default:
			i++
		}
	}
	return 0, errors.New("unterminated interpolated string")
}

// hole returns the length of an interpolation hole, its closing brace
// included.
func hole(s string) (int, error) {
	depth := 0
	for i := 0; i < len(s); {
		n, tok, err := lexOne(s[i:])
		if err != nil {
			return 0, err
		}
		switch {
		case tok == nil:
		case tok.is(tokPunct, "{"):
			depth++
		case tok.is(tokPunct, "}") && depth == 0:
			return i + 1, nil
		case tok.is(tokPunct, "}"):
			depth--
		}
		i += n
	}
	return 0, errors.New("unterminated interpolation hole")
}

// verbatimString decodes @"..." at the start of s, where "" is a quote.
func verbatimString(s string) (text string, n int, err error) {
	var b strings.Builder
	for i := 2; i < len(s); i++ {
		switch {
		case s[i] != '"':
			b.WriteByte(s[i])
		case i+1 < len(s) && s[i+1] == '"':
			b.WriteByte('"')
			i++
		default:
			return b.String(), i + 1, nil
		}
	}
	return "", 0, errors.New("unterminated verbatim string")
}

// regularString decodes "..." at the start of s.
func regularString(s string) (text string, n int, err error) {
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '"':
			return b.String(), i + 1, nil
		case '\n':
			return "", 0, errors.New("newline in string")
		case '\\':
			n, err := csEscape(&b, s[i+1:])
			if err != nil {
				return "", 0, err
			}
			i += n
		default:
			b.WriteByte(s[i])
		}
	}
	return "", 0, errors.New("unterminated string")
}

func csEscape(b *strings.Builder, s string) (int, error) {
	if s == "" {
		return 0, errors.New("trailing escape")
	}
	simple := map[byte]byte{'\\': '\\', '"': '"', '\'': '\'', 'n': '\n', 't': '\t', 'r': '\r', '0': 0}
	if c, ok := simple[s[0]]; ok {
		b.WriteByte(c)
		return 1, nil
	}
	if s[0] != 'u' || len(s) < 5 {
		return 0, fmt.Errorf(`escape \%c is not read`, s[0])
	}
	v, err := strconv.ParseUint(s[1:5], 16, 16)
	if err != nil {
		return 0, err
	}
	if r := rune(v); !utf16.IsSurrogate(r) {
		b.WriteRune(r)
		return 5, nil
	}
	// A character past U+FFFF is written as its two UTF-16 halves.
	if len(s) >= 11 && s[5:7] == `\u` {
		low, err := strconv.ParseUint(s[7:11], 16, 16)
		if r := utf16.DecodeRune(rune(v), rune(low)); err == nil && r != utf8.RuneError {
			b.WriteRune(r)
			return 11, nil
		}
	}
	return 0, fmt.Errorf(`escape \u%s is half of a character`, s[1:5])
}

// findDecl returns the index after toks' "<type> symbol" (or "enum
// symbol"), which must be there once.
func findDecl(toks []csToken, symbol string, types []string) (int, error) {
	at := -1
	for i := 1; i < len(toks); i++ {
		if toks[i].kind != tokIdent || toks[i].text != symbol || toks[i-1].kind != tokIdent {
			continue
		}
		typ := toks[i-1].text
		for _, t := range types {
			if typ != t && (!strings.HasSuffix(t, ",") || !strings.HasPrefix(typ, t)) {
				continue
			}
			if at >= 0 {
				return 0, errDeclared
			}
			at = i + 1
		}
	}
	if at < 0 {
		return 0, errRenamed
	}
	return at, nil
}

type tokReader struct {
	toks []csToken
	pos  int
}

func (r *tokReader) next() csToken {
	if r.pos >= len(r.toks) {
		return csToken{}
	}
	t := r.toks[r.pos]
	r.pos++
	return t
}

// expect reads the punctuation text.
func (r *tokReader) expect(text string) error {
	if t := r.next(); !t.is(tokPunct, text) {
		return fmt.Errorf("expected %q, got %q", text, t.text)
	}
	return nil
}

// newCall reads "= new" and the type it constructs, which when written must
// be typ, the declared one; it returns the token after them.
func (r *tokReader) newCall(typ string) (csToken, error) {
	if err := r.expect("="); err != nil {
		return csToken{}, err
	}
	if !r.next().is(tokIdent, "new") {
		return csToken{}, errors.New("not a constructor call")
	}
	t := r.next()
	if t.kind != tokIdent {
		return t, nil
	}
	if t.text != typ {
		return csToken{}, fmt.Errorf("constructs %s, not the declared %s", t.text, typ)
	}
	return r.next(), nil
}

// regexDecl reads "= new[ typ](@"...", [replacement,] options)".
func (r *tokReader) regexDecl(typ string, replace bool) (csSymbol, error) {
	t, err := r.newCall(typ)
	if err != nil {
		return csSymbol{}, err
	}
	if !t.is(tokPunct, "(") {
		return csSymbol{}, errors.New("not a constructor call")
	}
	pat := r.next()
	if pat.kind != tokString {
		return csSymbol{}, errors.New("the pattern is not one string literal")
	}
	sym := csSymbol{pattern: pat.text}
	if replace {
		if sym.replacement, err = r.replacement(); err != nil {
			return csSymbol{}, err
		}
	}
	if sym.options, err = r.options(); err != nil {
		return csSymbol{}, err
	}
	return sym, nil
}

// replacement reads ", replacement" after a RegexReplace's pattern.
func (r *tokReader) replacement() (string, error) {
	if err := r.expect(","); err != nil {
		return "", err
	}
	switch rep := r.next(); {
	case rep.kind == tokString:
		return rep.text, nil
	case rep.is(tokIdent, "string.Empty"):
		return "", nil
	default:
		return "", fmt.Errorf("replacement %q is not a literal", rep.text)
	}
}

// options reads the constructor's arguments after the pattern and the
// replacement up to its ")": none, or RegexOptions members joined by "|".
func (r *tokReader) options() ([]string, error) {
	t := r.next()
	if t.is(tokPunct, ")") {
		return nil, nil
	}
	if !t.is(tokPunct, ",") {
		return nil, fmt.Errorf("argument %q is not read (a concatenated pattern?)", t.text)
	}
	var opts []string
	for {
		t = r.next()
		name, ok := strings.CutPrefix(t.text, "RegexOptions.")
		if t.kind != tokIdent || !ok {
			return nil, fmt.Errorf("argument %q is not read", t.text)
		}
		opts = append(opts, name)
		switch t = r.next(); {
		case t.is(tokPunct, ")"):
			return opts, nil
		case !t.is(tokPunct, "|"):
			return nil, fmt.Errorf("argument %q is not read", t.text)
		}
	}
}

// listDecl reads "= new[ typ][(comparer)] { entries }": a HashSet's string
// entries, or a Dictionary's { "key", Value } entries' keys. Any other shape
// is refused, so no entry the reader cannot read drops out of the list.
func (r *tokReader) listDecl(typ string) (csSymbol, error) {
	t, err := r.newCall(typ)
	if err != nil {
		return csSymbol{}, err
	}
	if t.is(tokPunct, "(") {
		if err := r.comparer(); err != nil {
			return csSymbol{}, err
		}
		t = r.next()
	}
	if !t.is(tokPunct, "{") {
		return csSymbol{}, errors.New("no collection initializer")
	}
	dict := strings.HasPrefix(typ, "Dictionary<")
	var sym csSymbol
	for t = r.next(); !t.is(tokPunct, "}"); t = r.next() {
		v, err := r.listEntry(t, dict)
		if err != nil {
			return csSymbol{}, err
		}
		sym.values = append(sym.values, v)
		if t = r.next(); t.is(tokPunct, "}") {
			break
		}
		if !t.is(tokPunct, ",") {
			return csSymbol{}, fmt.Errorf("%q after entry %q is not read", t.text, v)
		}
	}
	return sym, nil
}

// comparer reads a collection's argument list after its "(": none, or an
// ordinal StringComparer, which finds a lower-case entry as the parser's
// lookup of the lowered extension does.
func (r *tokReader) comparer() error {
	t := r.next()
	if t.is(tokPunct, ")") {
		return nil
	}
	if !t.is(tokIdent, "StringComparer.Ordinal") && !t.is(tokIdent, "StringComparer.OrdinalIgnoreCase") {
		return fmt.Errorf("constructor argument %q is not read", t.text)
	}
	return r.expect(")")
}

// listEntry reads the entry that starts at t: a string literal, or for a
// Dictionary { "key", Value }, whose key it returns. The parser looks the
// lowered extension up, so an entry must be lower case.
func (r *tokReader) listEntry(t csToken, dict bool) (string, error) {
	if dict {
		if !t.is(tokPunct, "{") {
			return "", fmt.Errorf("entry %q is not { key, value }", t.text)
		}
		t = r.next()
	}
	if t.kind != tokString {
		return "", fmt.Errorf("entry %q is not one string literal", t.text)
	}
	if dict {
		if err := r.expect(","); err != nil {
			return "", err
		}
		if v := r.next(); v.kind != tokIdent {
			return "", fmt.Errorf("the value of entry %q is %q, not a name", t.text, v.text)
		}
		if err := r.expect("}"); err != nil {
			return "", err
		}
	}
	if strings.ToLower(t.text) != t.text {
		return "", fmt.Errorf("entry %q is not lower case", t.text)
	}
	return t.text, nil
}

// enumDecl reads members and their values, implicit ones counting on.
func (r *tokReader) enumDecl() (csSymbol, error) {
	if err := r.expect("{"); err != nil {
		return csSymbol{}, err
	}
	var sym csSymbol
	next := 0
	for t := r.next(); !t.is(tokPunct, "}"); t = r.next() {
		if t.kind != tokIdent {
			return csSymbol{}, fmt.Errorf("enum member %q is not read", t.text)
		}
		if r.pos < len(r.toks) && r.toks[r.pos].is(tokPunct, "=") {
			r.pos++
			v := r.next()
			n, err := strconv.Atoi(v.text)
			if v.kind != tokIdent || err != nil {
				return csSymbol{}, fmt.Errorf("enum value %q is not a number", v.text)
			}
			next = n
		}
		sym.members = append(sym.members, enumMember{name: t.text, value: next})
		next++
		if t = r.next(); t.is(tokPunct, "}") {
			break
		}
		if !t.is(tokPunct, ",") {
			return csSymbol{}, fmt.Errorf("%q after enum member %q is not read", t.text, sym.members[len(sym.members)-1].name)
		}
	}
	return sym, nil
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}
