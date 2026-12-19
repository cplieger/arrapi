package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/cplieger/arrapi/v4/releasename/internal/cslex"
)

// fixtureDecl is one upstream parser test file whose test cases join
// releasename/upstream's corpus; TestFixtureAssertions reads their asserted
// labels.
type fixtureDecl struct {
	ID       string `json:"id"`
	Upstream string `json:"upstream"`
	Path     string `json:"path"`
}

// fixtureFile is one fixture as testdata/golden/fixtures.json holds it.
type fixtureFile struct {
	Upstream string          `json:"upstream"`
	Path     string          `json:"path"`
	Methods  []fixtureMethod `json:"methods"`
}

// fixtureMethod is one test method with test case rows: its TestCase
// attributes' in order, then its TestCaseSource arrays'. Body is the
// identifiers its body names, from which the reader tells what it asserts;
// each case is its arguments as JSON: a string, null, or {"code": text}.
type fixtureMethod struct {
	Name  string              `json:"name"`
	Body  []string            `json:"body"`
	Cases [][]json.RawMessage `json:"cases"`
}

func (g *generator) fixture(ctx context.Context, f *fixtureDecl) {
	repo, commit := g.ref(f.Upstream)
	src, err := g.up.file(ctx, repo, commit, f.Path)
	if err != nil {
		g.refuse(&refusal{id: f.ID, reason: err.Error()})
		return
	}
	methods, err := extractFixture(src)
	if err == nil && len(methods) == 0 {
		err = errors.New("no [TestCase] method: renamed or removed")
	}
	if err != nil {
		g.refuse(&refusal{id: f.ID, reason: fmt.Sprintf("%s: %v", f.Path, err)})
		return
	}
	g.fixtures[f.ID] = fixtureFile{Upstream: f.Upstream, Path: f.Path, Methods: methods}
}

// extractFixture reads every method that a test case attribute marks,
// walking the file at member scope: each member's attribute lists, its head,
// then its body or initializer, skipped whole, or the members of a namespace
// or type body.
func extractFixture(src []byte) ([]fixtureMethod, error) {
	s, err := cslex.Lex(src)
	if err != nil {
		return nil, err
	}
	toks, err := s.Code()
	if err != nil {
		return nil, err
	}
	f := &fixtureReader{tokReader: tokReader{toks: toks}, src: src, fields: map[string][]int{}}
	if err := f.walk(); err != nil {
		return nil, err
	}
	if err := f.resolve(); err != nil {
		return nil, err
	}
	return f.out, nil
}

type fixtureReader struct {
	fields  map[string][]int // static object[] fields by name: their initializers' { indexes
	src     []byte
	out     []fixtureMethod
	sources []source
	tokReader
}

// source is a TestCaseSource that marks out[method], named by the token name.
type source struct {
	name   cslex.Token
	method int
}

// attrs is what a member's attribute lists hold: its test case rows, the
// test case sources it names, and the attributes not known to make no case.
type attrs struct {
	cases   [][]json.RawMessage
	sources []cslex.Token
	other   []cslex.Token
}

var (
	// caseless are the method attributes known to make no test case.
	caseless = []string{"Test", "Category", "Description", "Ignore", "Explicit", "Order", "TestOf", "Platform", "Retry", "Timeout", "NonParallelizable", "Parallelizable"}
	// methodProducers and paramProducers make test cases the reader cannot
	// see.
	methodProducers = []string{"Theory", "Combinatorial", "Pairwise", "Sequential"}
	paramProducers  = []string{"Values", "Range", "Random", "ValueSource"}
	// methodModifiers may open a test method's head; typeModifiers a type's.
	methodModifiers = []string{"public", "private", "internal", "protected", "static", "async", "virtual", "override", "sealed", "new", "unsafe"}
	typeModifiers   = []string{"public", "private", "internal", "protected", "static", "sealed", "abstract", "partial", "file", "unsafe", "new", "readonly", "ref"}
	scopeKeywords   = []string{"namespace", "class", "struct", "interface", "record"}
)

func (f *fixtureReader) walk() error {
	depth := 0
	for f.pos < len(f.toks) {
		if t := f.peek(); t.Is(cslex.Punct, "}") {
			if depth == 0 {
				return fail(t, "a } that closes no block")
			}
			depth, f.pos = depth-1, f.pos+1
			continue
		}
		opens, err := f.member()
		if err != nil {
			return err
		}
		if opens {
			depth++
		}
	}
	if depth > 0 {
		return fail(f.peek(), "an unterminated block")
	}
	return nil
}

// member reads one member; opens reports a namespace or type body, whose {
// it consumed.
func (f *fixtureReader) member() (opens bool, err error) {
	var a attrs
	for f.peek().Is(cslex.Punct, "[") {
		if err := f.attributeList(&a, false); err != nil {
			return false, err
		}
	}
	start := f.pos
	if err := f.head(); err != nil {
		return false, err
	}
	head := f.toks[start:f.pos]
	switch {
	case len(a.cases) > 0 || len(a.sources) > 0:
		return false, f.testMethod(&a, head)
	case f.peek().Is(cslex.Punct, "{") && keywordAfter(head, typeModifiers, scopeKeywords):
		f.pos++
		return true, nil
	case usingAlias(head):
		return false, fail(head[0], "a using alias in a fixture file is not read")
	}
	if name, ok := arrayField(head); ok && f.peek().Is(cslex.Punct, "{") {
		f.fields[name] = append(f.fields[name], f.pos)
	}
	return false, f.skipRest()
}

// arrayField reads a head that declares a static object[] field and ends
// before its initializer's {: "= {" or "= new object[] {" (or "new[] {"). It
// returns the field's name.
func arrayField(head []cslex.Token) (string, bool) {
	n := len(head)
	switch {
	case n > 4 && head[n-4].Keyword("new") && head[n-3].Keyword("object") && head[n-2].Is(cslex.Punct, "[") && head[n-1].Is(cslex.Punct, "]"):
		n -= 4
	case n > 3 && head[n-3].Keyword("new") && head[n-2].Is(cslex.Punct, "[") && head[n-1].Is(cslex.Punct, "]"):
		n -= 3
	}
	if n < 5 || !head[n-1].Is(cslex.Punct, "=") || head[n-2].Kind != cslex.Ident || !head[n-5].Keyword("object") || !head[n-4].Is(cslex.Punct, "[") || !head[n-3].Is(cslex.Punct, "]") {
		return "", false
	}
	mods := head[:n-5]
	if !slices.ContainsFunc(mods, func(t cslex.Token) bool { return t.Keyword("static") }) {
		return "", false
	}
	for _, t := range mods {
		if !slices.ContainsFunc(typeModifiers, t.Keyword) {
			return "", false
		}
	}
	return head[n-2].Text, true
}

// resolve adds each test case source's rows to its method: the elements of
// the static object[] field it names in the file, each one row; an element
// new object[] { ... } holds the row's arguments, any other element is the
// row's one argument.
func (f *fixtureReader) resolve() error {
	for _, src := range f.sources {
		at := f.fields[src.name.Text]
		if len(at) != 1 {
			return fail(src.name, "a test case source that is not one static object[] field in the file")
		}
		f.pos = at[0] + 1
		body, err := f.until("}", "initializer")
		if err != nil {
			return err
		}
		elems := split(body)
		if n := len(elems); n > 0 && len(elems[n-1]) == 0 {
			elems = elems[:n-1]
		}
		for _, e := range elems {
			args := [][]cslex.Token{e}
			if inner, ok := objectArray(e); ok {
				args = split(inner)
			}
			row, err := f.row(src.name, args)
			if err != nil {
				return err
			}
			f.out[src.method].Cases = append(f.out[src.method].Cases, row)
		}
	}
	return nil
}

// objectArray returns the elements of e when it is new object[] { ... }.
func objectArray(e []cslex.Token) ([]cslex.Token, bool) {
	if len(e) < 6 || !e[0].Keyword("new") || !e[1].Keyword("object") || !e[2].Is(cslex.Punct, "[") || !e[3].Is(cslex.Punct, "]") || !e[4].Is(cslex.Punct, "{") {
		return nil, false
	}
	depth := 0
	for i, t := range e[4:] {
		switch {
		case t.Is(cslex.Punct, "{"):
			depth++
		case t.Is(cslex.Punct, "}"):
			if depth--; depth == 0 {
				return e[5 : 4+i], 4+i == len(e)-1
			}
		}
	}
	return nil, false
}

// head moves to the token that ends a member's head at depth 0 of ( and [: a
// {, a ;, an =>, a } that closes the scope, or the end. It reads every
// parameter's attribute lists on the way.
func (f *fixtureReader) head() error {
	depth := 0
	for f.pos < len(f.toks) {
		t := f.toks[f.pos]
		switch {
		case depth == 0 && (t.Is(cslex.Punct, "{") || t.Is(cslex.Punct, ";") || t.Is(cslex.Punct, "}") || f.arrow()):
			return nil
		case depth > 0 && t.Is(cslex.Punct, "[") && (f.toks[f.pos-1].Is(cslex.Punct, "(") || f.toks[f.pos-1].Is(cslex.Punct, ",")):
			var a attrs
			if err := f.attributeList(&a, true); err != nil {
				return err
			}
			continue
		case t.Is(cslex.Punct, "(") || t.Is(cslex.Punct, "["):
			depth++
		case t.Is(cslex.Punct, ")") || t.Is(cslex.Punct, "]"):
			if depth--; depth < 0 {
				return fail(t, "a member's head closes more than it opens")
			}
		}
		f.pos++
	}
	return nil
}

// arrow reports whether the tokens at pos are =>.
func (f *fixtureReader) arrow() bool {
	return f.pos+1 < len(f.toks) && f.toks[f.pos].Is(cslex.Punct, "=") && f.toks[f.pos+1].Is(cslex.Punct, ">") && f.toks[f.pos].End == f.toks[f.pos+1].Start
}

// keywordAfter reports whether head is modifiers, then one of words.
func keywordAfter(head []cslex.Token, modifiers, words []string) bool {
	for _, t := range head {
		if slices.ContainsFunc(words, t.Keyword) {
			return true
		}
		if !slices.ContainsFunc(modifiers, t.Keyword) {
			return false
		}
	}
	return false
}

// usingAlias reports whether head is a using alias directive.
func usingAlias(head []cslex.Token) bool {
	if len(head) > 1 && head[0].Keyword("global") {
		head = head[1:]
	}
	return len(head) > 0 && head[0].Keyword("using") && slices.ContainsFunc(head, func(t cslex.Token) bool { return t.Is(cslex.Punct, "=") })
}

// skipRest moves past a member's body or initializer: a ;, a { block, or an
// => expression to its ;.
func (f *fixtureReader) skipRest() error {
	switch t := f.peek(); {
	case t.Is(cslex.Punct, ";"):
		f.pos++
	case t.Is(cslex.Punct, "{"):
		_, err := f.block(false)
		return err
	case f.arrow():
		f.pos += 2
		depth := 0
		for t := f.next(); !t.Is(cslex.Punct, ";") || depth > 0; t = f.next() {
			switch {
			case t.Kind == 0:
				return fail(t, "an unterminated expression body")
			case t.Is(cslex.Punct, "(") || t.Is(cslex.Punct, "[") || t.Is(cslex.Punct, "{"):
				depth++
			case t.Is(cslex.Punct, ")") || t.Is(cslex.Punct, "]") || t.Is(cslex.Punct, "}"):
				depth--
			}
		}
	}
	return nil
}

// block moves past the { block at pos; with names set it returns the names
// the block mentions: dotted names rebuilt, and a member access after a call
// or an index kept with its leading dot.
func (f *fixtureReader) block(names bool) ([]string, error) {
	open := f.next()
	var out []string
	for depth := 1; ; {
		t := f.next()
		switch {
		case t.Kind == 0:
			return nil, fail(open, "an unterminated block")
		case t.Is(cslex.Punct, "{"):
			depth++
		case t.Is(cslex.Punct, "}"):
			if depth--; depth == 0 {
				return out, nil
			}
		case names && t.Kind == cslex.Ident:
			out = append(out, dottedName(f.name(t)))
		case names && t.Is(cslex.Punct, ".") && f.peek().Kind == cslex.Ident:
			out = append(out, "."+dottedName(f.name(f.next())))
		}
	}
}

func dottedName(parts []cslex.Token) string {
	texts := make([]string, len(parts))
	for i, p := range parts {
		texts[i] = p.Text
	}
	return strings.Join(texts, ".")
}

// attributeList reads one attribute list, [[target:] attribute {, attribute}],
// into a; param marks a parameter's list.
func (f *fixtureReader) attributeList(a *attrs, param bool) error {
	f.pos++
	if f.peek().Kind == cslex.Ident && f.at(1, ":") && !f.at(2, ":") {
		f.pos += 2
	}
	for {
		if err := f.attribute(a, param); err != nil {
			return err
		}
		switch t := f.next(); {
		case t.Is(cslex.Punct, "]"):
			return nil
		case !t.Is(cslex.Punct, ","):
			return fail(t, "an attribute list is not read")
		}
		if f.peek().Is(cslex.Punct, "]") {
			f.pos++
			return nil
		}
	}
}

// at reports whether the token k after pos is the punctuation text.
func (f *fixtureReader) at(k int, text string) bool {
	return f.pos+k < len(f.toks) && f.toks[f.pos+k].Is(cslex.Punct, text)
}

func (f *fixtureReader) attribute(a *attrs, param bool) error {
	t := f.next()
	if t.Keyword("global") && f.at(0, ":") && f.at(1, ":") {
		f.pos += 2
		t = f.next()
	}
	if t.Kind != cslex.Ident {
		return fail(t, "an attribute name is not read")
	}
	parts := f.name(t)
	nunit, err := nunitName(parts)
	if err != nil {
		return err
	}
	var args [][]cslex.Token
	if f.peek().Is(cslex.Punct, "(") {
		f.pos++
		inner, err := f.until(")", "argument list")
		if err != nil {
			return err
		}
		args = split(inner)
	}
	base := strings.TrimSuffix(parts[len(parts)-1].Text, "Attribute")
	producers := methodProducers
	if param {
		producers = paramProducers
	}
	switch {
	case nunit != "" && param:
		return fail(t, "a test case attribute on a parameter is not read")
	case nunit == "TestCase":
		row, err := f.row(t, args)
		if err != nil {
			return err
		}
		a.cases = append(a.cases, row)
	case nunit == "TestCaseSource":
		name, ok := sourceName(args)
		if !ok {
			return fail(t, "a test case source that is not read")
		}
		a.sources = append(a.sources, name)
	case slices.Contains(producers, base):
		return fail(t, "an attribute that makes test cases the reader cannot see")
	case !slices.Contains(caseless, base):
		a.other = append(a.other, t)
	}
	return nil
}

// nunitName reads which of NUnit's test case attributes parts name:
// "TestCase" or "TestCaseSource", each with or without its Attribute
// suffix, bare or under NUnit.Framework, else "". A verbatim name without
// the suffix names no NUnit type, and any other name whose last part holds
// TestCase is refused.
func nunitName(parts []cslex.Token) (string, error) {
	last := parts[len(parts)-1]
	nunit := len(parts) == 1 || len(parts) == 3 && parts[0].Is(cslex.Ident, "NUnit") && parts[1].Is(cslex.Ident, "Framework")
	for _, name := range []string{"TestCase", "TestCaseSource"} {
		if nunit && (last.Text == name+"Attribute" || last.Text == name && !last.Verbatim) {
			return name, nil
		}
	}
	if strings.Contains(last.Text, "TestCase") {
		return "", fail(last, "an attribute that names TestCase in a form that is not read")
	}
	return "", nil
}

// sourceName reads a TestCaseSource's one argument, nameof(Name) or "Name",
// as the token that names the source.
func sourceName(args [][]cslex.Token) (cslex.Token, bool) {
	if len(args) != 1 {
		return cslex.Token{}, false
	}
	switch a := args[0]; {
	case len(a) == 1 && a[0].Kind == cslex.String:
		return a[0], true
	case len(a) == 4 && a[0].Keyword("nameof") && a[1].Is(cslex.Punct, "(") && a[2].Kind == cslex.Ident && a[3].Is(cslex.Punct, ")"):
		return a[2], true
	}
	return cslex.Token{}, false
}

// until returns the tokens from pos to the closer that ends the delimiter
// open before pos, at depth 0 of (, [ and {, and moves past that closer;
// what names the delimited text in a refusal.
func (f *fixtureReader) until(closer, what string) ([]cslex.Token, error) {
	start, depth := f.pos, 0
	for t := f.next(); t.Kind != 0; t = f.next() {
		switch {
		case depth == 0 && t.Is(cslex.Punct, closer):
			return f.toks[start : f.pos-1], nil
		case t.Is(cslex.Punct, "(") || t.Is(cslex.Punct, "[") || t.Is(cslex.Punct, "{"):
			depth++
		case t.Is(cslex.Punct, ")") || t.Is(cslex.Punct, "]") || t.Is(cslex.Punct, "}"):
			depth--
		}
	}
	return nil, fail(f.peek(), "an unterminated "+what)
}

// split cuts toks at the commas at depth 0 of (, [ and {; no tokens is no
// group.
func split(toks []cslex.Token) [][]cslex.Token {
	if len(toks) == 0 {
		return nil
	}
	var out [][]cslex.Token
	start, depth := 0, 0
	for i, t := range toks {
		switch {
		case depth == 0 && t.Is(cslex.Punct, ","):
			out, start = append(out, toks[start:i]), i+1
		case t.Is(cslex.Punct, "(") || t.Is(cslex.Punct, "[") || t.Is(cslex.Punct, "{"):
			depth++
		case t.Is(cslex.Punct, ")") || t.Is(cslex.Punct, "]") || t.Is(cslex.Punct, "}"):
			depth--
		}
	}
	return append(out, toks[start:])
}

// row encodes a test case's arguments: a string literal as a JSON string,
// null as null, anything else as {"code": its source}.
func (f *fixtureReader) row(name cslex.Token, args [][]cslex.Token) ([]json.RawMessage, error) {
	row := make([]json.RawMessage, 0, len(args))
	for _, arg := range args {
		v, err := f.literalArg(name, arg)
		if err != nil {
			return nil, err
		}
		row = append(row, v)
	}
	return row, nil
}

func (f *fixtureReader) literalArg(name cslex.Token, arg []cslex.Token) (json.RawMessage, error) {
	switch {
	case len(arg) == 0:
		return nil, fail(name, "an empty test case argument")
	case len(arg) == 1 && arg[0].Kind == cslex.String:
		return compactJSON(arg[0].Text)
	case len(arg) == 1 && arg[0].Keyword("null"):
		return json.RawMessage("null"), nil
	}
	for _, t := range arg {
		switch {
		case t.Kind == cslex.String || t.Kind == cslex.Interp:
			return nil, fail(t, "a test case argument is not one literal")
		case t.Is(cslex.Punct, "<"):
			return nil, fail(t, "a test case argument holding < is not read")
		}
	}
	return compactJSON(map[string]string{"code": string(f.src[arg[0].Start:arg[len(arg)-1].End])})
}

// testMethod reads the method that a's test cases or sources mark, at its
// head's end; a source's rows are added once the whole file is read.
func (f *fixtureReader) testMethod(a *attrs, head []cslex.Token) error {
	switch {
	case len(head) == 0:
		return fail(f.peek(), "test cases with no method after them")
	case len(a.other) > 0:
		return fail(a.other[0], "an attribute on a test case method is not read")
	}
	name, ok := methodName(head)
	if !ok || !f.peek().Is(cslex.Punct, "{") {
		return fail(head[0], "test cases on a member that is not a method of the form read")
	}
	body, err := f.block(true)
	if err != nil {
		return err
	}
	for _, name := range a.sources {
		f.sources = append(f.sources, source{name: name, method: len(f.out)})
	}
	f.out = append(f.out, fixtureMethod{Name: name, Body: body, Cases: a.cases})
	return nil
}

// methodName reads a test method's head: modifiers, a return type (void, or
// one name with optional generic arguments), the name, then a parameter list
// that ends the head. It returns the name.
func methodName(head []cslex.Token) (string, bool) {
	i := 0
	for i < len(head) && slices.ContainsFunc(methodModifiers, head[i].Keyword) {
		i++
	}
	if i == len(head) || head[i].Kind != cslex.Ident {
		return "", false
	}
	if i = typeEnd(head, i); i < 0 || i+1 >= len(head) || head[i].Kind != cslex.Ident || !head[i+1].Is(cslex.Punct, "(") {
		return "", false
	}
	depth := 0
	for j := i + 1; j < len(head); j++ {
		switch {
		case head[j].Is(cslex.Punct, "("):
			depth++
		case head[j].Is(cslex.Punct, ")"):
			if depth--; depth == 0 {
				return head[i].Text, j == len(head)-1
			}
		}
	}
	return "", false
}

// typeEnd returns the index after the type name (. name)* [<...>] at i, or -1
// when its generic arguments hold anything but names, dots and commas or do
// not close.
func typeEnd(head []cslex.Token, i int) int {
	i++
	for i+1 < len(head) && head[i].Is(cslex.Punct, ".") && head[i+1].Kind == cslex.Ident {
		i += 2
	}
	if i == len(head) || !head[i].Is(cslex.Punct, "<") {
		return i
	}
	for depth := 0; i < len(head); i++ {
		switch t := head[i]; {
		case t.Is(cslex.Punct, "<"):
			depth++
		case t.Is(cslex.Punct, ">"):
			if depth--; depth == 0 {
				return i + 1
			}
		case t.Kind != cslex.Ident && !t.Is(cslex.Punct, ".") && !t.Is(cslex.Punct, ","):
			return -1
		}
	}
	return -1
}

// fixturesJSON writes one case per line, so a refresh pull request's diff
// reads as the cases upstream added, changed or dropped.
func fixturesJSON(files map[string]fixtureFile) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("{")
	for i, id := range slices.Sorted(maps.Keys(files)) {
		if i > 0 {
			b.WriteString(",")
		}
		if err := writeFixture(&b, id, files[id]); err != nil {
			return nil, err
		}
	}
	b.WriteString("\n}\n")
	if !json.Valid(b.Bytes()) {
		return nil, errors.New("fixtures.json: invalid JSON")
	}
	return b.Bytes(), nil
}

func writeFixture(b *bytes.Buffer, id string, f fixtureFile) error {
	head, err := compactJSON(map[string]string{"upstream": f.Upstream, "path": f.Path})
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "\n  %q: {%s, \"methods\": [", id, head[1:len(head)-1])
	for j := range f.Methods {
		if j > 0 {
			b.WriteString(",")
		}
		if err := writeMethod(b, &f.Methods[j]); err != nil {
			return err
		}
	}
	b.WriteString("\n  ]}")
	return nil
}

func writeMethod(b *bytes.Buffer, m *fixtureMethod) error {
	name, err := compactJSON(m.Name)
	if err != nil {
		return err
	}
	body, err := compactJSON(m.Body)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "\n    {\"name\": %s, \"body\": %s, \"cases\": [", name, body)
	for k, c := range m.Cases {
		row, err := compactJSON(c)
		if err != nil {
			return err
		}
		if k > 0 {
			b.WriteString(",")
		}
		b.WriteString("\n      ")
		b.Write(row)
	}
	b.WriteString("\n    ]}")
	return nil
}

// compactJSON is json.Marshal without HTML escaping, as indentJSON writes.
func compactJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	err := enc.Encode(v)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), err
}
