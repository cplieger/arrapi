package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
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
		err = errors.New("no test case method: renamed or removed")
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
	// An interpolated string's holes are code that no check below sees.
	if i := slices.IndexFunc(toks, func(t cslex.Token) bool { return t.Kind == cslex.Interp }); i >= 0 {
		return nil, fail(toks[i], "a fixture file with an interpolated string")
	}
	members, err := cslex.Members(toks)
	if err != nil {
		return nil, err
	}
	f := &fixtureReader{toks: toks, src: src, lists: map[int]bool{}}
	for _, m := range members {
		if err := f.member(m); err != nil {
			return nil, err
		}
	}
	if err := f.file(); err != nil {
		return nil, err
	}
	if err := f.resolve(); err != nil {
		return nil, err
	}
	return f.out, nil
}

// fixtureReader reads a fixture file under one rule: a row is imported only
// when the file alone decides that NUnit runs it, with exactly those
// arguments. Code in other files (a base type, a module initializer, a
// global using) is outside the read.
type fixtureReader struct {
	lists   map[int]bool // the index of each attribute list's [
	src     []byte
	out     []fixtureMethod
	sources []source
	fields  []sourceField
	types   [][]cslex.Token // the head of each type the file declares
	// the first token of each using static directive and unmodeled attribute
	usingStatics, unmodeled []cslex.Token
	tokReader
	nunit bool // a using NUnit.Framework directive
}

// sourceField is a static object[] field with an array initializer: its
// name, and the index of the initializer's {.
type sourceField struct {
	name cslex.Token
	open int
}

// source is a TestCaseSource that marks out[method], naming a field by
// name; params are the method's parameter types.
type source struct {
	params []cslex.Token
	name   cslex.Token
	method int
}

type attrs struct {
	rows      []caseRow
	sources   []cslex.Token
	setups    []cslex.Token
	marks     []cslex.Token // the test case and setup attributes
	other     []cslex.Token // the attributes a test case method may not carry
	unmodeled []cslex.Token
}

type caseRow struct {
	args [][]cslex.Token
	at   cslex.Token
}

// testCase and testCaseSource are NUnit's test case attributes, and test
// the one attribute a test case method may carry beside them.
const testCase, testCaseSource, test = "TestCase", "TestCaseSource", "Test"

var (
	// modeled are the attribute names a fixture file may carry, each spelled
	// as nunitBase reads: NUnit's test case, test, fixture and setup
	// attributes. Only the two test case attributes take arguments.
	modeled = []string{testCase, testCaseSource, test, "TestFixture", "SetUp", "TearDown", "OneTimeSetUp", "OneTimeTearDown"}
	// setups mark the methods NUnit runs around the cases, any of which could
	// skip or fail them all.
	setups = []string{"SetUp", "TearDown", "OneTimeSetUp", "OneTimeTearDown"}
	// methodProducers and paramProducers make test cases the reader cannot
	// see.
	methodProducers = []string{"Theory", "Combinatorial", "Pairwise", "Sequential"}
	paramProducers  = []string{"Values", "Range", "Random", "ValueSource"}
)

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
	f.unmodeled = append(f.unmodeled, a.unmodeled...)
	head := f.toks[m.Head:m.End]
	f.pos = m.End
	if m.Types > 1 {
		return nil // file refuses the nested type that holds m
	}
	name, field := arrayField(head)
	field = field && f.peek().Is(cslex.Punct, "{")
	if len(a.marks) > 0 && (m.Types == 0 || field || cslex.DeclaresType(head)) {
		return fail(a.marks[0], "a test case or setup attribute on a member that is not a method")
	}
	switch {
	case cslex.DeclaresType(head):
		f.types = append(f.types, head)
	case m.Types == 0:
		return f.directive(head, m.Owner)
	case field:
		f.fields = append(f.fields, sourceField{name: name, open: m.End})
	default:
		return f.classMethod(&a, m)
	}
	return nil
}

func (f *fixtureReader) classMethod(a *attrs, m cslex.Member) error {
	head := f.toks[m.Head:m.End]
	name, ok := method(head)
	switch {
	case !ok || !f.peek().Is(cslex.Punct, "{"):
		return fail(f.toks[m.Head], "a fixture member that is not a void method or a static object[] field")
	case len(a.rows) > 0 || len(a.sources) > 0:
		return f.testMethod(a, head, name)
	case len(a.setups) > 0 && (!head[0].Keyword("public") || !head[len(head)-2].Is(cslex.Punct, "(") || !f.toks[m.End+1].Is(cslex.Punct, "}")):
		return fail(a.setups[0], "a setup method that is not public, parameterless and empty")
	}
	return nil
}

// directive notes, for file, a using directive outside every type. One
// inside a namespace, or an alias, could make a bare attribute name bind to
// another type.
func (f *fixtureReader) directive(head []cslex.Token, owner string) error {
	u := head
	if len(u) > 0 && u[0].Keyword("global") {
		u = u[1:]
	}
	switch {
	case len(u) < 2 || !u[0].Keyword("using"):
		return nil
	case owner != "":
		return fail(head[0], "a using directive inside a namespace is not read")
	case u[1].Keyword("static"):
		f.usingStatics = append(f.usingStatics, head[0])
	case assignAt(head, head) < len(head):
		return fail(head[0], "a using alias in a fixture file is not read")
	case len(u) == 4 && u[1].Is(cslex.Ident, "NUnit") && u[2].Is(cslex.Punct, ".") && u[3].Is(cslex.Ident, "Framework"):
		f.nunit = true
	}
	return nil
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
		if err := f.paramLists(); err != nil {
			return err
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

// paramLists reads the attribute lists that open the parameter at pos.
func (f *fixtureReader) paramLists() error {
	for f.peek().Is(cslex.Punct, "[") {
		var a attrs
		if err := f.attributeList(&a, true); err != nil {
			return err
		}
		if len(a.marks) > 0 {
			return fail(a.marks[0], "a test case or setup attribute on a member that is not a method")
		}
		f.unmodeled = append(f.unmodeled, a.unmodeled...)
	}
	return nil
}

// arrayField reads a head that declares a static object[] field and ends
// before its initializer's {: "= {", "= new object[] {" or "= new[] {". It
// returns the field's name.
func arrayField(head []cslex.Token) (cslex.Token, bool) {
	n := len(head)
	switch {
	case n > 4 && head[n-4].Keyword("new") && isObjectArray(head[n-3:]):
		n -= 4
	case n > 3 && head[n-3].Keyword("new") && isBrackets(head[n-2:]):
		n -= 3
	}
	if n < 5 || !head[n-1].Is(cslex.Punct, "=") || head[n-2].Kind != cslex.Ident || !isObjectArray(head[n-5:n-2]) || !staticModifiers(head[:n-5]) {
		return cslex.Token{}, false
	}
	return head[n-2], true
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

func (f *fixtureReader) file() error {
	switch {
	case len(f.types) == 0:
		return nil
	case len(f.types) > 1:
		return fail(f.types[1][0], "a fixture file that declares another type")
	case len(f.usingStatics) > 0:
		return fail(f.usingStatics[0], "a fixture file with a using static directive")
	case len(f.unmodeled) > 0:
		return fail(f.unmodeled[0], "a fixture file with an attribute the reader does not model")
	case !f.nunit: // so a bare attribute name binds to NUnit's or fails to compile
		return fail(f.types[0][0], "a fixture file with no using NUnit.Framework directive")
	}
	name, ok := plainClass(f.types[0])
	switch {
	case !ok:
		return fail(name, "a fixture type that is not a plain class")
	case slices.Contains(modeled, name.Text) || strings.HasSuffix(name.Text, "Attribute"):
		return fail(name, "a fixture class named like an attribute")
	}
	return f.code()
}

// code refuses, for file, a [ that opens neither a read attribute list nor
// [], since an attribute in a body can mark a local function NUnit finds, and
// a static object[] field no source names.
func (f *fixtureReader) code() error {
	for i, t := range f.toks {
		if t.Is(cslex.Punct, "[") && !f.lists[i] && (i+1 == len(f.toks) || !f.toks[i+1].Is(cslex.Punct, "]")) {
			return fail(t, "a [ that opens neither an attribute list nor []")
		}
	}
	for _, fd := range f.fields {
		if !slices.ContainsFunc(f.sources, func(s source) bool { return s.name.Text == fd.name.Text }) {
			return fail(fd.name, "a static object[] field no test case source names")
		}
	}
	return nil
}

// plainClass returns the name of the class head declares, or the token that
// keeps it from a class with no partial, abstract, type or value parameters.
func plainClass(head []cslex.Token) (cslex.Token, bool) {
	i := 0
	for ; cslex.Modifier(head[i]); i++ {
		if head[i].Keyword("partial") || head[i].Keyword("abstract") {
			return head[i], false
		}
	}
	switch {
	case !head[i].Keyword("class"):
		return head[i], false
	case i+2 < len(head) && !head[i+2].Is(cslex.Punct, ":"):
		return head[i+2], false
	}
	return head[i+1], true
}

func (f *fixtureReader) resolve() error {
	for i := range f.sources {
		src := &f.sources[i]
		var at []sourceField
		for _, fd := range f.fields {
			if fd.name.Text == src.name.Text {
				at = append(at, fd)
			}
		}
		if len(at) != 1 {
			return fail(src.name, "a test case source that is not one static object[] field of its type")
		}
		rows, err := f.sourceRows(src, at[0])
		if err != nil {
			return err
		}
		f.out[src.method].Cases = append(f.out[src.method].Cases, rows...)
	}
	return nil
}

func (f *fixtureReader) sourceRows(src *source, fd sourceField) ([][]json.RawMessage, error) {
	if t, ok := f.otherMention(fd.name); ok {
		return nil, fail(t, "a test case source named outside its declaration")
	}
	f.pos = fd.open + 1
	body, err := f.until("}")
	if err != nil {
		return nil, err
	}
	if !f.peek().Is(cslex.Punct, ";") {
		return nil, fail(f.peek(), "a test case source whose initializer is not one array")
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
	return f.row(e[0], initializer(inner), src.params, pairs)
}

// row encodes one test case row at at, whose arguments must pair one to one
// with params, so NUnit fills no default and packs no params array.
func (f *fixtureReader) row(at cslex.Token, args [][]cslex.Token, params []cslex.Token, fits func([]cslex.Token, cslex.Token) bool) ([]json.RawMessage, error) {
	if len(args) != len(params) {
		return nil, fail(at, "a test case row whose arguments do not match its method's parameters")
	}
	row := make([]json.RawMessage, len(args))
	for i, arg := range args {
		if !fits(arg, params[i]) {
			return nil, fail(firstOr(arg, at), argForm)
		}
		var err error
		if row[i], err = f.encode(arg); err != nil {
			return nil, err
		}
	}
	return row, nil
}

const argForm = "a test case argument in a form its parameter's type does not admit"

// valueTypes are the upstream types whose members a source row may name, by
// spelling: the donors' parameter types. What a member is (a value, a
// property or a method group) is decided in another file, outside the read.
var valueTypes = []string{"Quality", "QualitySource", "Resolution", "Modifier"}

func pairs(arg []cslex.Token, typ cslex.Token) bool {
	if typ.Keyword("string") {
		return len(arg) == 1 && arg[0].Kind == cslex.String
	}
	return slices.Contains(valueTypes, typ.Text) && len(arg) == 3 && arg[0].Is(cslex.Ident, typ.Text) && arg[1].Is(cslex.Punct, ".") && arg[2].Kind == cslex.Ident
}

// literalPairs admits the forms the donors' TestCase rows use.
func literalPairs(arg []cslex.Token, typ cslex.Token) bool {
	if len(arg) != 1 {
		return false
	}
	switch t := arg[0]; {
	case typ.Keyword("string"):
		return t.Kind == cslex.String || t.Keyword("null")
	case typ.Keyword("bool"):
		return t.Keyword("true") || t.Keyword("false")
	case typ.Keyword("int"):
		_, err := strconv.ParseInt(t.Text, 10, 32)
		return t.Kind == cslex.Number && err == nil
	}
	return false
}

// encode writes a test case argument: a string literal as a JSON string,
// null as null, any other form as {"code": its source}.
func (f *fixtureReader) encode(arg []cslex.Token) (json.RawMessage, error) {
	switch {
	case arg[0].Kind == cslex.String:
		return compactJSON(arg[0].Text)
	case arg[0].Keyword("null"):
		return json.RawMessage("null"), nil
	}
	return compactJSON(map[string]string{"code": string(f.src[arg[0].Start:arg[len(arg)-1].End])})
}

// otherMention returns an identifier or string literal that names the field
// whose declarator is decl, other than decl itself and the sources' own
// TestCaseSource arguments.
func (f *fixtureReader) otherMention(decl cslex.Token) (cslex.Token, bool) {
	own := map[int]bool{decl.Start: true}
	for _, src := range f.sources {
		own[src.name.Start] = true
	}
	for _, t := range f.toks {
		if !own[t.Start] && (t.Kind == cslex.Ident || t.Kind == cslex.String) && t.Text == decl.Text {
			return t, true
		}
	}
	return cslex.Token{}, false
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
// block reads a test method's body as the identifiers it names. The
// projection keeps no operators, so inside parentheses (the parser call's
// argument list included) an assignment or a named argument would read as the
// variable passed: both are refused.
func (f *fixtureReader) block() ([]string, error) {
	open := f.next()
	var out []string
	parens := 0
	for depth := 1; ; {
		t := f.next()
		i := f.pos - 1
		switch {
		case t.Kind == 0:
			return nil, fail(open, "an unterminated block")
		case t.Is(cslex.Punct, "("):
			parens++
		case t.Is(cslex.Punct, ")"):
			parens--
		case parens > 0 && writes(f.toks, i):
			return nil, fail(t, "an assignment inside an argument list is not read")
		case parens > 0 && namedArgument(f.toks, i):
			return nil, fail(t, "a named argument is not read")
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

// writes reports whether toks[i] writes a variable: =, a compound
// assignment (<<= and >>= included), ++ or --; ==, !=, <=, >= and => do not.
func writes(toks []cslex.Token, i int) bool {
	glued := func(a int) bool { return a >= 0 && a+1 < len(toks) && toks[a].End == toks[a+1].Start }
	t := toks[i]
	switch {
	case cslex.Assignment(toks, i):
		return true
	case t.Is(cslex.Punct, "+") || t.Is(cslex.Punct, "-"):
		return glued(i) && toks[i+1].Is(cslex.Punct, t.Text)
	case !t.Is(cslex.Punct, "=") || !glued(i-1) || glued(i) && (toks[i+1].Is(cslex.Punct, "=") || toks[i+1].Is(cslex.Punct, ">")):
		return false
	}
	if p := toks[i-1]; p.Is(cslex.Punct, "<") || p.Is(cslex.Punct, ">") {
		return glued(i-2) && toks[i-2].Is(cslex.Punct, p.Text)
	}
	return toks[i-1].Kind == cslex.Punct && strings.Contains("+-*/%&|^?", toks[i-1].Text)
}

// namedArgument reports whether toks[i] is the colon of a named argument:
// an identifier right after ( or , then a colon that is not ::.
func namedArgument(toks []cslex.Token, i int) bool {
	if !toks[i].Is(cslex.Punct, ":") || i < 2 || toks[i-1].Kind != cslex.Ident {
		return false
	}
	if i+1 < len(toks) && toks[i+1].Is(cslex.Punct, ":") && toks[i].End == toks[i+1].Start {
		return false
	}
	return toks[i-2].Is(cslex.Punct, "(") || toks[i-2].Is(cslex.Punct, ",")
}

func firstOr(toks []cslex.Token, or cslex.Token) cslex.Token {
	if len(toks) > 0 {
		return toks[0]
	}
	return or
}

func dottedName(parts []cslex.Token) string {
	texts := make([]string, len(parts))
	for i, p := range parts {
		texts[i] = p.Text
	}
	return strings.Join(texts, ".")
}

// attributeList reads one attribute list, [attribute {, attribute}], into
// a; param marks a parameter's list. A target (method:, return:, ...) is
// refused, since it can move an attribute where NUnit does not look.
func (f *fixtureReader) attributeList(a *attrs, param bool) error {
	f.lists[f.pos] = true
	f.pos++
	if f.peek().Kind == cslex.Ident && f.colonAt(1) && !f.colonAt(2) {
		return fail(f.peek(), "an attribute target is not read")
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

// attribute reads one attribute into a, refusing a producer of cases the
// reader cannot see.
func (f *fixtureReader) attribute(a *attrs, param bool) error {
	t, last, nunit, err := f.attributeName()
	if err != nil {
		return err
	}
	if !slices.Contains(modeled, nunit) {
		a.unmodeled = append(a.unmodeled, last)
	}
	var inner []cslex.Token
	if f.peek().Is(cslex.Punct, "(") {
		f.pos++
		if inner, err = f.until(")"); err != nil {
			return err
		}
	}
	base := strings.TrimSuffix(last.Text, "Attribute")
	switch {
	case nunit == testCase || nunit == testCaseSource:
		a.marks = append(a.marks, t)
		return nunitAttribute(a, t, nunit, split(inner), param)
	case !param && slices.Contains(methodProducers, base), param && slices.Contains(paramProducers, base):
		return fail(t, "an attribute that makes test cases the reader cannot see")
	case len(inner) > 0 && slices.Contains(modeled, nunit): // TestFixture's run it once per argument set
		return fail(t, "a fixture, test or setup attribute with arguments is not read")
	case slices.Contains(setups, nunit):
		a.setups = append(a.setups, t)
		a.marks = append(a.marks, t)
	}
	if !param && nunit != test {
		a.other = append(a.other, t)
	}
	return nil
}

// attributeName reads an attribute's name: its first token, its last part,
// and the name nunitBase reads. It refuses a name that holds TestCase but is
// not one of NUnit's two test case attributes.
func (f *fixtureReader) attributeName() (first, last cslex.Token, nunit string, err error) {
	first = f.next()
	global := first.Keyword("global") && f.colonAt(0) && f.colonAt(1)
	if global {
		f.pos += 2
		first = f.next()
	}
	if first.Kind != cslex.Ident {
		return first, first, "", fail(first, "an attribute name is not read")
	}
	parts := f.name(first)
	last = parts[len(parts)-1]
	nunit = nunitBase(parts, global)
	if nunit != testCase && nunit != testCaseSource && strings.Contains(last.Text, "TestCase") {
		return first, last, "", fail(last, "an attribute that names TestCase in a form that is not read")
	}
	return first, last, nunit, nil
}

func nunitAttribute(a *attrs, t cslex.Token, nunit string, args [][]cslex.Token, param bool) error {
	switch {
	case param:
		return fail(t, "a test case attribute on a parameter is not read")
	case nunit == testCase:
		for _, arg := range args {
			if len(arg) > 1 && arg[0].Kind == cslex.Ident && cslex.Assignment(arg, 1) {
				return fail(arg[0], argForm) // a named property, not an argument
			}
		}
		a.rows = append(a.rows, caseRow{at: t, args: args})
		return nil
	}
	name, ok := sourceName(args)
	if !ok {
		return fail(t, "a test case source named other than by nameof(Name) or a string")
	}
	a.sources = append(a.sources, name)
	return nil
}

// nunitBase returns the name, without its Attribute suffix, of an attribute
// written the way NUnit's are: bare, or under NUnit.Framework (which
// global:: requires), and never verbatim without the suffix, which names no
// NUnit type. It returns "" for any other spelling.
func nunitBase(parts []cslex.Token, global bool) string {
	last := parts[len(parts)-1]
	base := strings.TrimSuffix(last.Text, "Attribute")
	switch {
	case base == last.Text && last.Verbatim:
		return ""
	case len(parts) == 1 && !global, len(parts) == 3 && parts[0].Is(cslex.Ident, "NUnit") && parts[1].Is(cslex.Ident, "Framework"):
		return base
	}
	return ""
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

// testMethod reads the method that a's rows or sources mark, at its head's
// end; a source's rows are added once the whole file is read.
func (f *fixtureReader) testMethod(a *attrs, head []cslex.Token, name string) error {
	switch {
	case len(a.other) > 0:
		return fail(a.other[0], "an attribute on a test case method is not read")
	case !head[0].Keyword("public"):
		return fail(head[0], "test cases on a method that is not public")
	}
	params, err := plainParams(head)
	if err != nil {
		return err
	}
	if len(a.sources) > 0 && len(params) == 0 {
		return fail(head[0], "a test case source method with no parameters")
	}
	cases := make([][]json.RawMessage, len(a.rows))
	for i, r := range a.rows {
		if cases[i], err = f.row(r.at, r.args, params, literalPairs); err != nil {
			return err
		}
	}
	body, err := f.block()
	if err != nil {
		return err
	}
	for _, src := range a.sources {
		f.sources = append(f.sources, source{name: src, method: len(f.out), params: params})
	}
	f.out = append(f.out, fixtureMethod{Name: name, Body: body, Cases: cases})
	return nil
}

func method(head []cslex.Token) (string, bool) {
	i := 0
	if len(head) > 0 && (head[0].Keyword("public") || head[0].Keyword("private")) {
		i++
	}
	if i+2 >= len(head) || !head[i].Keyword("void") || head[i+1].Kind != cslex.Ident || !head[i+2].Is(cslex.Punct, "(") {
		return "", false
	}
	r := &tokReader{toks: head, pos: i + 3}
	_, err := r.until(")")
	return head[i+1].Text, err == nil && r.pos == len(head)
}

func plainParams(head []cslex.Token) ([]cslex.Token, error) {
	open := parameterList(head, head)
	params := split(head[open+1 : len(head)-1])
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
			return nil, fail(firstOr(p[r.pos:], head[open]), "a test case method parameter that is not read")
		}
		types[i] = p[n-2]
	}
	return types, nil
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
