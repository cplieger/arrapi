package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"strconv"
	"strings"
	"testing"
)

// tableRow is one row of a committed table: its ID and the source text of
// every other field it sets.
type tableRow struct {
	fields map[string]string
	id     string
}

// committedTable reads the rows of the table variable name in
// patterns_gen.go, which the upstream package keeps unexported.
func committedTable(t *testing.T, name string) []tableRow {
	t.Helper()
	return readTable(t, rootPath(repoRoot, generated), name)
}

// readTable reads the rows of the table variable name in the Go file file.
func readTable(t *testing.T, file, name string) []tableRow {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	src := readText(t, file)
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			vs := spec.(*ast.ValueSpec)
			if len(vs.Names) != 1 || vs.Names[0].Name != name || len(vs.Values) != 1 {
				continue
			}
			list, ok := vs.Values[0].(*ast.CompositeLit)
			if !ok {
				t.Fatalf("%s is not a composite literal", name)
			}
			rows := make([]tableRow, 0, len(list.Elts))
			for _, elt := range list.Elts {
				rows = append(rows, readRow(t, fset, src, elt))
			}
			return rows
		}
	}
	t.Fatalf("%s declares no %s", file, name)
	return nil
}

// readList reads the rows of a composite literal's source text, such as a
// row's Specs field.
func readList(t *testing.T, src string) []tableRow {
	t.Helper()
	fset := token.NewFileSet()
	e, err := parser.ParseExprFrom(fset, "", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	list, ok := e.(*ast.CompositeLit)
	if !ok {
		t.Fatalf("%q is not a composite literal", src)
	}
	rows := make([]tableRow, 0, len(list.Elts))
	for _, elt := range list.Elts {
		rows = append(rows, readRow(t, fset, src, elt))
	}
	return rows
}

func readRow(t *testing.T, fset *token.FileSet, src string, elt ast.Expr) tableRow {
	t.Helper()
	lit, ok := elt.(*ast.CompositeLit)
	if !ok {
		t.Fatalf("row at %s is not a composite literal", fset.Position(elt.Pos()))
	}
	r := tableRow{fields: map[string]string{}}
	for _, e := range lit.Elts {
		kv, ok := e.(*ast.KeyValueExpr)
		if !ok {
			t.Fatalf("row at %s has an unkeyed field", fset.Position(e.Pos()))
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok {
			t.Fatalf("row at %s has a field key that is no name", fset.Position(e.Pos()))
		}
		value := src[fset.Position(kv.Value.Pos()).Offset:fset.Position(kv.Value.End()).Offset]
		if key.Name == "ID" || key.Name == "Ported" {
			s, err := strconv.Unquote(value)
			if err != nil {
				t.Fatalf("%s at %s: %v", key.Name, fset.Position(e.Pos()), err)
			}
			value = s
		}
		r.fields[key.Name] = value
	}
	r.id = r.fields["ID"]
	return r
}

// TestCommittedTableMatchesManifest holds the committed patterns_gen.go to
// the committed manifest, since the upstream package never reads the
// manifest: the generated header, each symbol once, a Ported hash exactly
// where the manifest names an override (that override's in overrides.go and
// the snapshot pattern's), and each format once per kind its files name.
func TestCommittedTableMatchesManifest(t *testing.T) {
	m, err := loadManifest(rootPath(repoRoot, manifestFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Run("the generated header", func(t *testing.T) {
		if gen := readText(t, rootPath(repoRoot, generated)); !strings.HasPrefix(gen, generatedHeader+recordHeader) {
			t.Errorf("patterns_gen.go does not open with:\n%s", generatedHeader+recordHeader)
		}
		if _, _, err := readRecorded(rootPath(repoRoot, generated), m); err != nil {
			t.Error(err)
		}
	})
	t.Run("the symbols", func(t *testing.T) {
		overrides, err := readOverrides(rootPath(repoRoot, overrideFile))
		if err != nil {
			t.Fatal(err)
		}
		var snapshot map[string]original
		readJSONFile(t, rootPath(repoRoot, upstreamFile), &snapshot)
		want := map[string]string{}
		for _, s := range m.Symbols {
			want[s.ID] = ""
			if s.Override != "" {
				want[s.ID] = overrides[s.Override]
			}
		}
		got := map[string]string{}
		for _, r := range committedTable(t, "symbolTable") {
			if _, dup := got[r.id]; dup {
				t.Errorf("%s generated twice", r.id)
			}
			got[r.id] = r.fields["Ported"]
			if sum := patternSHA256(snapshot[r.id].Pattern); r.fields["Ported"] != "" && r.fields["Ported"] != sum {
				t.Errorf("%s: Ported %s, the snapshot's pattern hashes to %s", r.id, r.fields["Ported"], sum)
			}
		}
		if !maps.Equal(got, want) {
			t.Errorf("symbol table %v, manifest %v (id: Ported)", got, want)
		}
	})
	t.Run("the formats", func(t *testing.T) {
		// A format file's kind is that of its upstream's source enum.
		kindOf := map[string]string{}
		for _, s := range m.Symbols {
			switch s.ID {
			case "source-enum/episode":
				kindOf[s.Upstream] = "releasename.Episode"
			case "source-enum/movie":
				kindOf[s.Upstream] = "releasename.Movie"
			}
		}
		want := map[string]bool{}
		for _, f := range m.CustomFormats {
			for upstream := range f.Files {
				want[f.ID+" "+kindOf[upstream]] = true
			}
		}
		got := map[string]bool{}
		for _, r := range committedTable(t, "formatTable") {
			key := r.id + " " + r.fields["Kind"]
			if got[key] {
				t.Errorf("%s generated twice", key)
			}
			got[key] = true
		}
		if !maps.Equal(got, want) {
			t.Errorf("format table %v, manifest %v", got, want)
		}
	})
}

// TestModuleFilesFollowTheRoot holds the tool module to the root module's
// go line, which the refresh workflow's setup-go reads from the root's
// go.mod, and to the root's LICENSE and NOTICE.
func TestModuleFilesFollowTheRoot(t *testing.T) {
	goLine := func(name string) string {
		for line := range strings.SplitSeq(readText(t, name), "\n") {
			if strings.HasPrefix(line, "go ") {
				return line
			}
		}
		t.Fatalf("%s has no go line", name)
		return ""
	}
	if tool, root := goLine("go.mod"), goLine(rootPath(repoRoot, "go.mod")); tool != root {
		t.Errorf("go.mod %q, the root's %q", tool, root)
	}
	for _, name := range []string{"LICENSE", "NOTICE"} {
		if readText(t, name) != readText(t, rootPath(repoRoot, name)) {
			t.Errorf("%s is not the root's", name)
		}
	}
}
