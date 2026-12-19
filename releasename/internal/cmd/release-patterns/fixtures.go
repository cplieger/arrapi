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

// extractFixture reads every method that a test case attribute or source
// marks, walking the file's members.
func extractFixture(src []byte) ([]fixtureMethod, error) {
	s, err := cslex.Lex(src)
	if err != nil {
		return nil, err
	}
	toks, err := s.Code()
	if err != nil {
		return nil, err
	}
	members, err := cslex.Members(toks)
	if err != nil {
		return nil, err
	}
	f := &fixtureReader{toks: toks, src: src, fields: map[field][]int{}, statics: map[string][]staticMember{}, partial: map[string]bool{}}
	for _, m := range members {
		if err := f.member(m); err != nil {
			return nil, err
		}
	}
	if err := f.resolve(); err != nil {
		return nil, err
	}
	return f.out, nil
}

type fixtureReader struct {
	fields  map[field][]int           // static object[] fields: their initializers' { indexes
	statics map[string][]staticMember // per type path, its static members
	partial map[string]bool           // the paths of partial types, whose other parts other files may hold
	src     []byte
	out     []fixtureMethod
	sources []source
	// for sourceType: the first token of each type, indexer, using static
	// directive and unmodeled attribute in the file
	types, indexers, usingStatics, unmodeled []cslex.Token
	tokReader
}

// staticMember is a static member at its first token; source is its name
// when it is a static object[] field with an array initializer, else "".
type staticMember struct {
	source string
	at     cslex.Token
}

// field is a member's name in the type that declares it.
type field struct {
	name, scope string
}

// source is a TestCaseSource that marks out[method], named by name in the
// type scope; params are the method's parameter types.
type source struct {
	scope  string
	params []cslex.Token
	name   cslex.Token
	method int
}

// attrs is what a member's attribute lists hold: its test case rows, the
// test case sources it names, the attributes not known to make no case, and
// the names of those outside modeled and caseless or under a namespace NUnit
// does not use.
type attrs struct {
	cases     [][]json.RawMessage
	sources   []cslex.Token
	other     []cslex.Token
	unmodeled []cslex.Token
}

// testCase and testCaseSource are NUnit's test case attributes.
const testCase, testCaseSource = "TestCase", "TestCaseSource"

var (
	// modeled, with caseless, are the attribute names a file with a source
	// may carry, by spelling: NUnit's test case, fixture and setup attributes,
	// none of which changes a member NUnit's lookup of a source finds.
	modeled = []string{testCase, testCaseSource, "TestFixture", "SetUp", "TearDown", "OneTimeSetUp", "OneTimeTearDown"}
	// caseless are the method attributes known to make no test case.
	caseless = []string{"Test", "Category", "Description", "Ignore", "Explicit", "Order", "TestOf", "Platform", "Retry", "Timeout", "NonParallelizable", "Parallelizable"}
	// methodProducers and paramProducers make test cases the reader cannot
	// see.
	methodProducers = []string{"Theory", "Combinatorial", "Pairwise", "Sequential"}
	paramProducers  = []string{"Values", "Range", "Random", "ValueSource"}
)

// member reads m's attribute lists and its parameters', records m for
// sourceType and, for a test method, reads its body.
func (f *fixtureReader) member(m cslex.Member) error {
	var a attrs
	for f.pos = m.Attrs; f.pos < m.Head; {
		if err := f.attributeList(&a, false); err != nil {
			return err
		}
	}
	if err := f.paramAttributes(m); err != nil {
		return err
	}
	head := f.toks[m.Head:m.End]
	if m.Opens != "" && slices.ContainsFunc(head, func(t cslex.Token) bool { return t.Keyword("partial") }) {
		f.partial[m.Opens] = true
	}
	f.pos = m.End
	f.record(m, a.unmodeled)
	switch {
	case len(a.cases) > 0 || len(a.sources) > 0:
		return f.testMethod(&a, head, m.Owner)
	case usingAlias(head):
		return fail(head[0], "a using alias in a fixture file is not read")
	}
	return nil
}

// record notes, for sourceType, what m declares and the unmodeled attributes
// on it; pos is at m's end, so it runs before testMethod reads the body.
func (f *fixtureReader) record(m cslex.Member, unmodeled []cslex.Token) {
	head := f.toks[m.Head:m.End]
	f.unmodeled = append(f.unmodeled, unmodeled...)
	switch {
	case cslex.DeclaresType(head):
		f.types = append(f.types, head[0])
	case usingStatic(head):
		f.usingStatics = append(f.usingStatics, head[0])
	case indexer(head):
		f.indexers = append(f.indexers, head[0])
	}
	if m.Opens != "" || !static(head) {
		return
	}
	sm := staticMember{at: head[0]}
	if name, ok := arrayField(head); ok && f.peek().Is(cslex.Punct, "{") {
		key := field{name: name, scope: m.Owner}
		f.fields[key] = append(f.fields[key], m.End)
		sm.source = name
	}
	f.statics[m.Owner] = append(f.statics[m.Owner], sm)
}

// indexer reports whether head declares an indexer, whose name in the
// compiled type (Item, or its IndexerName) NUnit's lookup also sees.
func indexer(head []cslex.Token) bool {
	for i := 0; i+1 < len(head); i++ {
		if head[i].Keyword("this") && head[i+1].Is(cslex.Punct, "[") {
			return true
		}
	}
	return false
}

// usingStatic reports whether head is a [global] using static directive.
func usingStatic(head []cslex.Token) bool {
	if len(head) > 0 && head[0].Keyword("global") {
		head = head[1:]
	}
	return len(head) > 1 && head[0].Keyword("using") && head[1].Keyword("static")
}

func static(head []cslex.Token) bool {
	for i := 0; i < len(head) && cslex.Modifier(head[i]); i++ {
		if head[i].Keyword("static") || head[i].Keyword("const") {
			return true
		}
	}
	return false
}

// paramAttributes reads the attribute lists that open each parameter of m's
// parameter list, if it has one.
func (f *fixtureReader) paramAttributes(m cslex.Member) error {
	open := parameterList(f.toks[m.Head:m.End], f.toks[m.Head:])
	if open < 0 {
		return nil
	}
	f.pos = m.Head + open
	return f.parameters()
}

// parameters reads, from the ( at pos to its ), the attribute lists at the
// start of each parameter.
func (f *fixtureReader) parameters() error {
	for f.pos++; ; {
		for f.peek().Is(cslex.Punct, "[") {
			var a attrs
			if err := f.attributeList(&a, true); err != nil {
				return err
			}
			f.unmodeled = append(f.unmodeled, a.unmodeled...)
		}
		depth := 0
		for t := f.next(); depth > 0 || !t.Is(cslex.Punct, ","); t = f.next() {
			switch {
			case t.Kind == 0, depth == 0 && t.Is(cslex.Punct, ")"):
				return nil
			case opener(t):
				depth++
			case closer(t):
				depth--
			}
		}
	}
}

func usingAlias(head []cslex.Token) bool {
	if len(head) > 1 && head[0].Keyword("global") {
		head = head[1:]
	}
	return len(head) > 2 && head[0].Keyword("using") && assignAt(head, head) < len(head)
}

// arrayField reads a head that declares a static object[] field and ends
// before its initializer's {: "= {", "= new object[] {" or "= new[] {". It
// returns the field's name.
func arrayField(head []cslex.Token) (string, bool) {
	n := len(head)
	switch {
	case n > 4 && head[n-4].Keyword("new") && isObjectArray(head[n-3:]):
		n -= 4
	case n > 3 && head[n-3].Keyword("new") && isBrackets(head[n-2:]):
		n -= 3
	}
	if n < 5 || !head[n-1].Is(cslex.Punct, "=") || head[n-2].Kind != cslex.Ident || !isObjectArray(head[n-5:n-2]) || !staticModifiers(head[:n-5]) {
		return "", false
	}
	return head[n-2].Text, true
}

func isObjectArray(t []cslex.Token) bool {
	return len(t) == 3 && t[0].Keyword("object") && isBrackets(t[1:])
}

func isBrackets(t []cslex.Token) bool {
	return len(t) == 2 && t[0].Is(cslex.Punct, "[") && t[1].Is(cslex.Punct, "]")
}

func staticModifiers(mods []cslex.Token) bool {
	static := false
	for _, t := range mods {
		if !cslex.Modifier(t) {
			return false
		}
		static = static || t.Keyword("static")
	}
	return static
}

func (f *fixtureReader) resolve() error {
	named := map[field]bool{}
	for _, src := range f.sources {
		named[field{name: src.name.Text, scope: src.scope}] = true
	}
	for i := range f.sources {
		src := &f.sources[i]
		if err := f.sourceType(src, named); err != nil {
			return err
		}
		rows, err := f.sourceRows(src)
		if err != nil {
			return err
		}
		f.out[src.method].Cases = append(f.out[src.method].Cases, rows...)
	}
	return nil
}

// sourceType refuses src unless the file alone decides what NUnit's read of
// the field runs and finds: one type, neither partial nor generic, with no
// static member but its sources and no indexer, in a file with no using
// static directive and no attribute outside modeled and caseless.
func (f *fixtureReader) sourceType(src *source, named map[field]bool) error {
	switch {
	case f.partial[src.scope]:
		return fail(src.name, "a test case source of a partial type")
	case strings.Contains(src.scope, "`"):
		return fail(src.name, "a test case source of a generic type")
	case len(f.types) > 1:
		return fail(f.types[1], "a test case source in a file that declares another type")
	case len(f.usingStatics) > 0:
		return fail(f.usingStatics[0], "a test case source in a file with a using static directive")
	case len(f.unmodeled) > 0:
		return fail(f.unmodeled[0], "a test case source in a file with an attribute the reader does not model")
	case len(f.indexers) > 0:
		return fail(f.indexers[0], "a test case source beside an indexer")
	}
	for _, sm := range f.statics[src.scope] {
		if !named[field{name: sm.source, scope: src.scope}] {
			return fail(sm.at, "a test case source whose type has another static member")
		}
	}
	return nil
}

// sourceRows reads the rows of the static object[] field src names, one per element.
func (f *fixtureReader) sourceRows(src *source) ([][]json.RawMessage, error) {
	at := f.fields[field{name: src.name.Text, scope: src.scope}]
	switch {
	case len(at) != 1:
		return nil, fail(src.name, "a test case source that is not one static object[] field of its type")
	case f.mentions(src.name.Text) != 1:
		return nil, fail(src.name, "a test case source named outside its declaration")
	}
	f.pos = at[0] + 1
	body, err := f.until("}")
	if err != nil {
		return nil, err
	}
	if !f.peek().Is(cslex.Punct, ";") {
		return nil, fail(src.name, "a test case source whose initializer is not one array")
	}
	rows := [][]json.RawMessage{}
	for _, e := range initializer(body) {
		row, err := f.sourceRow(src, e)
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func (f *fixtureReader) sourceRow(src *source, e []cslex.Token) ([]json.RawMessage, error) {
	if len(e) == 0 {
		return nil, fail(src.name, "an empty test case source element")
	}
	inner, ok := objectArray(e)
	if !ok {
		return nil, fail(e[0], "a test case source element that is not new object[] { ... }")
	}
	args := initializer(inner)
	if len(args) != len(src.params) {
		return nil, fail(e[0], "a test case source row whose arguments do not match its method's parameters")
	}
	for i, arg := range args {
		if !pairs(arg, src.params[i]) {
			return nil, fail(e[0], "a test case source argument that is not a string literal or a member of its parameter's type")
		}
	}
	return f.row(src.name, args)
}

// valueTypes are the upstream types whose members a source row may name, by
// spelling: the donors' parameter types. What a member is (a value, a
// property or a method group) is decided in another file, outside the read.
var valueTypes = []string{"Quality", "QualitySource", "Resolution", "Modifier"}

// pairs reports whether arg fits the parameter type typ: one string literal
// for string, or typ.Member for a typ of valueTypes.
func pairs(arg []cslex.Token, typ cslex.Token) bool {
	if typ.Keyword("string") {
		return len(arg) == 1 && arg[0].Kind == cslex.String
	}
	return slices.Contains(valueTypes, typ.Text) && len(arg) == 3 && arg[0].Is(cslex.Ident, typ.Text) && arg[1].Is(cslex.Punct, ".") && arg[2].Kind == cslex.Ident
}

// mentions counts the file's mentions of name but the sources' own
// TestCaseSource arguments: each identifier and string literal that equals
// it, and every interpolated string, whose holes are code inside one token.
func (f *fixtureReader) mentions(name string) int {
	own := map[int]bool{}
	for _, src := range f.sources {
		own[src.name.Start] = true
	}
	n := 0
	for _, t := range f.toks {
		if !own[t.Start] && (t.Kind == cslex.Ident || t.Kind == cslex.String) && t.Text == name || t.Kind == cslex.Interp {
			n++
		}
	}
	return n
}

// initializer is a collection initializer's elements: an optional comma
// after the last is no element.
func initializer(toks []cslex.Token) [][]cslex.Token {
	elems := split(toks)
	if n := len(elems); n > 0 && len(elems[n-1]) == 0 {
		elems = elems[:n-1]
	}
	return elems
}

// objectArray returns the elements of e when it is new object[] { ... }.
func objectArray(e []cslex.Token) ([]cslex.Token, bool) {
	if len(e) < 6 || !e[0].Keyword("new") || !isObjectArray(e[1:4]) || !e[4].Is(cslex.Punct, "{") {
		return nil, false
	}
	r := &tokReader{toks: e, pos: 5}
	inner, err := r.until("}")
	return inner, err == nil && r.pos == len(e)
}

// block moves past the { block at pos, returning the names it mentions:
// dotted names rebuilt, and a member access after a call or an index kept
// with its leading dot.
func (f *fixtureReader) block() ([]string, error) {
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
			depth--
			if depth == 0 {
				return out, nil
			}
		case t.Kind == cslex.Ident:
			out = append(out, dottedName(f.name(t)))
		case t.Is(cslex.Punct, ".") && f.peek().Kind == cslex.Ident:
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
	if f.peek().Kind == cslex.Ident && f.colonAt(1) && !f.colonAt(2) {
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

func (f *fixtureReader) colonAt(k int) bool {
	return f.pos+k < len(f.toks) && f.toks[f.pos+k].Is(cslex.Punct, ":")
}

// attribute reads one attribute into a: a test case's row, a test case
// source's name, or an attribute not known to make no case; it refuses a
// producer of cases the reader cannot see.
func (f *fixtureReader) attribute(a *attrs, param bool) error {
	t := f.next()
	global := t.Keyword("global") && f.colonAt(0) && f.colonAt(1)
	if global {
		f.pos += 2
		t = f.next()
	}
	if t.Kind != cslex.Ident {
		return fail(t, "an attribute name is not read")
	}
	parts := f.name(t)
	if !modeledName(parts, global) {
		a.unmodeled = append(a.unmodeled, parts[len(parts)-1])
	}
	nunit, err := nunitName(parts, global)
	if err != nil {
		return err
	}
	var args [][]cslex.Token
	if f.peek().Is(cslex.Punct, "(") {
		f.pos++
		inner, err := f.until(")")
		if err != nil {
			return err
		}
		args = split(inner)
	}
	if nunit != "" {
		return f.nunitAttribute(a, t, nunit, args, param)
	}
	base := strings.TrimSuffix(parts[len(parts)-1].Text, "Attribute")
	switch {
	case !param && slices.Contains(methodProducers, base), param && slices.Contains(paramProducers, base):
		return fail(t, "an attribute that makes test cases the reader cannot see")
	case !param && !slices.Contains(caseless, base):
		a.other = append(a.other, t)
	}
	return nil
}

// nunitAttribute adds a TestCase's row or a TestCaseSource's name to a.
func (f *fixtureReader) nunitAttribute(a *attrs, t cslex.Token, nunit string, args [][]cslex.Token, param bool) error {
	switch {
	case param:
		return fail(t, "a test case attribute on a parameter is not read")
	case nunit == testCaseSource:
		name, ok := sourceName(args)
		if !ok {
			return fail(t, "a test case source that is not read")
		}
		a.sources = append(a.sources, name)
		return nil
	}
	row, err := f.row(t, args)
	if err != nil {
		return err
	}
	a.cases = append(a.cases, row)
	return nil
}

// nunitName reads which of NUnit's test case attributes parts name:
// "TestCase" or "TestCaseSource", each with or without its Attribute
// suffix, bare or under NUnit.Framework (which global:: requires), else "".
// A verbatim name without the suffix names no NUnit type, and any other name
// whose last part holds TestCase is refused.
func nunitName(parts []cslex.Token, global bool) (string, error) {
	last := parts[len(parts)-1]
	for _, name := range []string{testCase, testCaseSource} {
		if nunitPath(parts, global) && (last.Text == name+"Attribute" || last.Text == name && !last.Verbatim) {
			return name, nil
		}
	}
	if strings.Contains(last.Text, "TestCase") {
		return "", fail(last, "an attribute that names TestCase in a form that is not read")
	}
	return "", nil
}

// modeledName reports whether parts, an attribute's name, is one of modeled
// or caseless, written the way NUnit's are.
func modeledName(parts []cslex.Token, global bool) bool {
	base := strings.TrimSuffix(parts[len(parts)-1].Text, "Attribute")
	return nunitPath(parts, global) && (slices.Contains(modeled, base) || slices.Contains(caseless, base))
}

// nunitPath reports whether parts name a type the way NUnit's are written:
// bare, or under NUnit.Framework (which global:: requires).
func nunitPath(parts []cslex.Token, global bool) bool {
	return len(parts) == 1 && !global || len(parts) == 3 && parts[0].Is(cslex.Ident, "NUnit") && parts[1].Is(cslex.Ident, "Framework")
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
	case arg[0].Kind == cslex.Ident && cslex.Assignment(arg, 1):
		return nil, fail(arg[0], "a named test case property is not read")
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
func (f *fixtureReader) testMethod(a *attrs, head []cslex.Token, scope string) error {
	switch {
	case len(head) == 0:
		return fail(f.peek(), "test cases with no method after them")
	case len(a.other) > 0:
		return fail(a.other[0], "an attribute on a test case method is not read")
	}
	name, ok := methodName(head)
	switch {
	case !ok || !f.peek().Is(cslex.Punct, "{"):
		return fail(head[0], "test cases on a member that is not a method of the form read")
	case !runnable(head):
		return fail(head[0], "test cases on a method that is not a plain void method")
	}
	var params []cslex.Token
	if len(a.sources) > 0 {
		var err error
		if params, err = sourceParams(head); err != nil {
			return err
		}
	}
	body, err := f.block()
	if err != nil {
		return err
	}
	for _, src := range a.sources {
		f.sources = append(f.sources, source{name: src, method: len(f.out), scope: scope, params: params})
	}
	f.out = append(f.out, fixtureMethod{Name: name, Body: body, Cases: a.cases})
	return nil
}

// methodName reads a test method's head: modifiers, a return type (void, or
// one name with optional generic arguments), the name, then a parameter list
// that ends the head. It returns the name.
func methodName(head []cslex.Token) (string, bool) {
	i := 0
	for i < len(head) && cslex.Modifier(head[i]) {
		i++
	}
	if i == len(head) || head[i].Kind != cslex.Ident {
		return "", false
	}
	if i = typeEnd(head, i); i < 0 || i+1 >= len(head) || head[i].Kind != cslex.Ident || !head[i+1].Is(cslex.Punct, "(") {
		return "", false
	}
	r := &tokReader{toks: head, pos: i + 2}
	_, err := r.until(")")
	return head[i].Text, err == nil && r.pos == len(head)
}

// runnable reports whether head, a method methodName read, is void and not
// async: a case of any other method needs an expected result the reader
// does not read, or is one NUnit does not run.
func runnable(head []cslex.Token) bool {
	i := 0
	for ; cslex.Modifier(head[i]); i++ {
		if head[i].Keyword("async") {
			return false
		}
	}
	return head[i].Keyword("void")
}

// sourceParams returns the parameter types of a source's method, whose head
// methodName read; each parameter must be its attribute lists, a type that
// is one identifier, a name and an optional = default.
func sourceParams(head []cslex.Token) ([]cslex.Token, error) {
	open := parameterList(head, head)
	params := split(head[open+1 : len(head)-1])
	if len(params) == 0 {
		return nil, fail(head[open], "a test case source method with no parameters")
	}
	types := make([]cslex.Token, len(params))
	for i, p := range params {
		r := &tokReader{toks: p}
		for r.peek().Is(cslex.Punct, "[") {
			r.pos++
			if _, err := r.until("]"); err != nil {
				return nil, err
			}
		}
		n := r.pos + 2
		if n > len(p) || p[n-2].Kind != cslex.Ident || p[n-1].Kind != cslex.Ident || n < len(p) && (n+1 == len(p) || !cslex.Assignment(p, n)) {
			return nil, fail(head[open], "a test case source method parameter that is not read")
		}
		types[i] = p[n-2]
	}
	return types, nil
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
			depth--
			if depth == 0 {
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
