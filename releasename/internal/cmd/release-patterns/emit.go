package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

func parseGo(name string) (*ast.File, error) {
	return parser.ParseFile(token.NewFileSet(), name, nil, 0)
}

// constBlocks returns each const declaration's specs.
func constBlocks(f *ast.File) [][]*ast.ValueSpec {
	var blocks [][]*ast.ValueSpec
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		var specs []*ast.ValueSpec
		for _, spec := range gd.Specs {
			if vs, ok := spec.(*ast.ValueSpec); ok {
				specs = append(specs, vs)
			}
		}
		blocks = append(blocks, specs)
	}
	return blocks
}

const (
	recordHeader = "// Imported from patterns.manifest.json on "
	recordLine   = "//   - "
)

var (
	recordHeaderRE = regexp.MustCompile(`\n// Imported from patterns\.manifest\.json on (\d{4}-\d{2}-\d{2}) at:\n`)
	recordLineRE   = regexp.MustCompile(`^// {3}- (\S+) ([0-9a-f]{40})$`)
)

const licenceHeader = `// SPDX-License-Identifier: GPL-3.0-or-later AND GPL-3.0-only AND MIT
// SPDX-FileCopyrightText: 2026 cplieger
// SPDX-FileCopyrightText: Sonarr contributors
// SPDX-FileCopyrightText: Radarr contributors
// SPDX-FileCopyrightText: 2021 TRaSH
//
// The patterns, lists and custom format specifications below are copied as
// published from Sonarr, Radarr and TRaSH-Guides (THIRD_PARTY_NOTICES.md)
// and written as Go table rows by cplieger's release-patterns generator, on
// the date and at the commits the next lines record.
`

// readRecorded reads the import date and the commit of each of m's upstreams
// from the header emit writes, refusing a header that lacks one, holds a
// malformed date or line, or names a repository twice or one the manifest
// does not import.
func readRecorded(name string, m *manifest) (commits map[string]string, date string, err error) {
	b, err := os.ReadFile(name)
	if err != nil {
		return nil, "", err
	}
	loc := recordHeaderRE.FindSubmatchIndex(b)
	if loc == nil {
		return nil, "", fmt.Errorf("%s: no %q header", name, recordHeader+"<yyyy-mm-dd> at:")
	}
	date, after := string(b[loc[2]:loc[3]]), string(b[loc[1]:])
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		return nil, "", fmt.Errorf("%s: import date %s is not a calendar date", name, date)
	}
	byRepo := map[string]string{}
	for line := range strings.SplitSeq(after, "\n") {
		if !strings.HasPrefix(line, recordLine) {
			break
		}
		r := recordLineRE.FindStringSubmatch(line)
		if r == nil {
			return nil, "", fmt.Errorf("%s: header line %q is not %q with a 40-hex commit", name, line, recordLine+"<owner>/<repo> <commit>")
		}
		if _, dup := byRepo[r[1]]; dup {
			return nil, "", fmt.Errorf("%s records %s twice", name, r[1])
		}
		byRepo[r[1]] = r[2]
	}
	commits = map[string]string{}
	for _, upstream := range slices.Sorted(maps.Keys(m.Upstreams)) {
		repo := m.Upstreams[upstream].Repo
		c, ok := byRepo[repo]
		if !ok {
			return nil, "", fmt.Errorf("%s records no commit of %s: to import it, add the line %q under the header", name, repo, recordLine+repo+" <commit>")
		}
		commits[upstream] = c
		delete(byRepo, repo)
	}
	if len(byRepo) > 0 {
		return nil, "", fmt.Errorf("%s records %s, which the manifest does not import", name, strings.Join(slices.Sorted(maps.Keys(byRepo)), ", "))
	}
	return commits, date, nil
}

// stripRecord is a generated table without its import record (the date line
// and the commit lines under it), which a refresh rewrites when only the
// commits move; a file with no record is returned as it is.
func stripRecord(b []byte) []byte {
	loc := recordHeaderRE.FindIndex(b)
	if loc == nil {
		return b
	}
	end := loc[1]
	for bytes.HasPrefix(b[end:], []byte(recordLine)) {
		i := bytes.IndexByte(b[end:], '\n')
		if i < 0 {
			end = len(b)
			break
		}
		end += i + 1
	}
	return slices.Concat(b[:loc[0]+1], b[end:])
}

// readConstNames lists the constants of type typ, so a manifest naming
// a missing one is refused instead of generating code that does not build.
// The block's first spec carries the type; the rest repeat it by iota.
func readConstNames(name, typ string) (map[string]bool, error) {
	f, err := parseGo(name)
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, block := range constBlocks(f) {
		if id, ok := block[0].Type.(*ast.Ident); !ok || id.Name != typ {
			continue
		}
		for _, vs := range block {
			for _, n := range vs.Names {
				names[n.Name] = true
			}
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("%s: no %s constants", name, typ)
	}
	return names, nil
}

// readOverrides reads overrides.go's override values: name to the hash of
// the upstream text each ports.
func readOverrides(name string) (map[string]string, error) {
	f, err := parseGo(name)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	ast.Inspect(f, func(n ast.Node) bool {
		vs, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		for i, id := range vs.Names {
			if i < len(vs.Values) {
				if sum, ok := overrideUpstream(vs.Values[i]); ok {
					out[id.Name] = sum
				}
			}
		}
		return false
	})
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: no override values", name)
	}
	return out, nil
}

// overrideUpstream reads the upstream field of an override{...} literal.
func overrideUpstream(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.CompositeLit)
	if !ok {
		return "", false
	}
	if typ, ok := lit.Type.(*ast.Ident); !ok || typ.Name != "override" {
		return "", false
	}
	for _, elt := range lit.Elts {
		field, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		id, idOK := field.Key.(*ast.Ident)
		val, valOK := field.Value.(*ast.BasicLit)
		if idOK && valOK && id.Name == "upstream" {
			sum, err := strconv.Unquote(val.Value)
			return sum, err == nil
		}
	}
	return "", false
}

// emit writes patterns_gen.go: every imported string literal goes through Go
// quoting, and comments carry only names and paths the manifest declares.
func (g *generator) emit() ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("// Code generated by release-patterns generate; DO NOT EDIT.\n\n" + licenceHeader + "\n")
	b.WriteString(recordHeader + g.date + " at:\n")
	for _, name := range slices.Sorted(maps.Keys(g.m.Upstreams)) {
		repo, commit := g.ref(name)
		fmt.Fprintf(&b, "%s%s %s\n", recordLine, repo, commit)
	}
	b.WriteString("\npackage upstream\n\nimport (\n\"github.com/cplieger/arrapi/v4/releasename\"\n\"github.com/cplieger/arrapi/v4/releasename/internal/netregex\"\n\"github.com/cplieger/arrapi/v4/releasename/internal/table\"\n)\n\nvar symbolTable = []table.Symbol{\n")
	for i := range g.symbols {
		g.emitSymbol(&b, &g.symbols[i])
	}
	b.WriteString("}\n\nvar formatTable = []table.Format{\n")
	for i := range g.formats {
		g.emitFormat(&b, &g.formats[i])
	}
	b.WriteString("}\n")
	return format.Source(b.Bytes())
}

// emitSymbol writes one entry, its provenance in the comment above it.
func (g *generator) emitSymbol(b *bytes.Buffer, s *genSymbol) {
	d := s.decl
	repo, _ := g.ref(d.Upstream)
	fmt.Fprintf(b, "// %s: %s %s %s, %s\n", d.ID, repo, d.Path, d.Symbol, s.rule)
	if len(s.members) > 0 {
		fmt.Fprintf(b, "// members %s\n", strings.Join(s.members, ", "))
	}
	fmt.Fprintf(b, "{ID: %s,\n", quote(d.ID))
	switch {
	case s.ported != "":
		fmt.Fprintf(b, "Ported: %s,\n", quote(s.ported))
	case s.pattern != "":
		fmt.Fprintf(b, "Pattern: %s,\n", quote(s.pattern))
		fmt.Fprintf(b, "Options: netregex.Options{IgnoreCase: %t, IgnorePatternWhitespace: %t},\n", s.options.IgnoreCase, s.options.IgnorePatternWhitespace)
	}
	if d.Kind == kindReplace {
		fmt.Fprintf(b, "Replacement: %s,\n", quote(s.replacement))
	}
	if len(d.Groups) > 0 {
		b.WriteString("Groups: map[string]releasename.Source{")
		for _, k := range slices.Sorted(maps.Keys(d.Groups)) {
			fmt.Fprintf(b, "%s: releasename.%s, ", quote(k), d.Groups[k])
		}
		b.WriteString("},\n")
	}
	if len(s.values) > 0 {
		b.WriteString("Values: []string{")
		for _, v := range s.values {
			b.WriteString(quote(v) + ", ")
		}
		b.WriteString("},\n")
	}
	b.WriteString("},\n")
}

func (g *generator) emitFormat(b *bytes.Buffer, f *genFormat) {
	repo, _ := g.ref(upstreamTrash)
	fmt.Fprintf(b, "// %s: %s %s, trash_id %s\n", f.decl.ID, repo, f.file.Path, f.file.TrashID)
	if f.decl.Codec != "" {
		fmt.Fprintf(b, "{ID: %s, Codec: releasename.%s, Kind: %s, Specs: []table.Spec{\n", quote(f.decl.ID), f.decl.Codec, kinds[f.kind])
	} else {
		fmt.Fprintf(b, "{ID: %s, Label: %s, Kind: %s, Specs: []table.Spec{\n", quote(f.decl.ID), quote(f.decl.Label), kinds[f.kind])
	}
	for i := range f.specs {
		s := &f.specs[i]
		fmt.Fprintf(b, "// %s: %s\n", s.spec.Name, s.rule)
		fmt.Fprintf(b, "{Kind: %s, Negate: %t, Required: %t,\n", quote(s.kind), s.spec.Negate, s.spec.Required)
		if s.pattern != "" {
			fmt.Fprintf(b, "Pattern: %s,\n", quote(s.pattern))
		}
		if len(s.sources) > 0 {
			b.WriteString("Sources: []releasename.Source{")
			for _, src := range s.sources {
				b.WriteString("releasename." + src + ", ")
			}
			b.WriteString("},\n")
		}
		b.WriteString("},\n")
	}
	b.WriteString("}},\n")
}

// kinds spells a format's kind as the releasename.Kind its row carries.
var kinds = map[string]string{"episode": "releasename.Episode", "movie": "releasename.Movie"}

// quote prefers a raw string for text with escapes, which keeps a generated
// pattern's regex escapes readable.
func quote(s string) string {
	if strings.ContainsAny(s, `\"`) && strconv.CanBackquote(s) {
		return "`" + s + "`"
	}
	return strconv.Quote(s)
}
