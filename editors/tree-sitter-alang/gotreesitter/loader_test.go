package alang

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

func collectSampleFiles(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", "..", "examples", "*", "*.al"))
	if err != nil {
		t.Fatalf("glob examples: %v", err)
	}
	sample := filepath.Join("..", "..", "..", "editors", "vscode", "sample.al")
	files = append(files, sample)
	sort.Strings(files)
	if len(files) == 0 {
		t.Fatal("no .al files found")
	}
	return files
}

func assertNoErrors(t *testing.T, lang *gotreesitter.Language, n *gotreesitter.Node, path string) {
	t.Helper()
	if n == nil {
		t.Fatalf("%s: nil root node", path)
	}
	if n.HasError() {
		t.Fatalf("%s: parse tree has errors:\n%s", path, n.SExpr(lang))
	}
	var walk func(cur *gotreesitter.Node)
	walk = func(cur *gotreesitter.Node) {
		if cur.IsError() || cur.IsMissing() {
			t.Fatalf("%s: found error/missing node %q at [%d:%d]",
				path, cur.Type(lang), cur.StartByte(), cur.EndByte())
		}
		for i := 0; i < cur.ChildCount(); i++ {
			walk(cur.Child(i))
		}
	}
	walk(n)
}

func TestLanguageAndRegistry(t *testing.T) {
	lang, err := Language()
	if err != nil {
		t.Fatalf("Language(): %v", err)
	}
	if lang == nil {
		t.Fatal("Language() returned nil")
	}
	if lang.ExternalScanner == nil {
		t.Fatal("Language().ExternalScanner is nil")
	}

	entry := grammars.DetectLanguage("script.al")
	if entry == nil || entry.Name != "alang" {
		t.Fatalf("DetectLanguage(script.al) = %+v, want alang", entry)
	}
	byName := grammars.DetectLanguageByName("alang")
	if byName == nil || byName.Name != "alang" {
		t.Fatalf("DetectLanguageByName(alang) = %+v, want alang", byName)
	}
	byAlias := grammars.DetectLanguageByName("al")
	if byAlias == nil || byAlias.Name != "alang" {
		t.Fatalf("DetectLanguageByName(al) = %+v, want alang", byAlias)
	}
}

func TestParseAllExampleFiles(t *testing.T) {
	lang, err := Language()
	if err != nil {
		t.Fatalf("Language(): %v", err)
	}
	parser := gotreesitter.NewParser(lang)

	for _, f := range collectSampleFiles(t) {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		tree, err := parser.Parse(src)
		if err != nil {
			t.Fatalf("parse %s: %v", f, err)
		}
		root := tree.RootNode()
		assertNoErrors(t, lang, root, f)
		if got, want := root.EndByte(), uint32(len(src)); got != want {
			t.Fatalf("%s: root end byte = %d, want %d", f, got, want)
		}
	}
}

func TestScannerSerializationRoundTrip(t *testing.T) {
	lang, err := Language()
	if err != nil {
		t.Fatalf("Language(): %v", err)
	}
	sc := newAlangScanner(lang)
	payload := sc.Create()
	defer sc.Destroy(payload)

	state := payload.(*alangScannerState)
	state.Indents = []uint16{0, 4, 8, 12}
	state.Delimiters = []delimiterFlags{
		flagFormat | flagDoubleQuote | flagTriple,
		flagSingleQuote,
	}
	state.InsideInterpolatedString = false

	buf := make([]byte, 256)
	n1 := sc.Serialize(payload, buf)
	if n1 <= 0 {
		t.Fatalf("Serialize returned %d, want > 0", n1)
	}

	payload2 := sc.Create()
	defer sc.Destroy(payload2)
	sc.Deserialize(payload2, buf[:n1])

	buf2 := make([]byte, 256)
	n2 := sc.Serialize(payload2, buf2)
	if n1 != n2 || !bytes.Equal(buf[:n1], buf2[:n2]) {
		t.Fatalf("round-trip mismatch: %x vs %x", buf[:n1], buf2[:n2])
	}

	// Empty snapshot resets to initial state.
	sc.Deserialize(payload2, nil)
	n3 := sc.Serialize(payload2, buf2)
	if n3 != 2 || buf2[0] != 0 || buf2[1] != 0 {
		t.Fatalf("empty deserialize serialized to %x, want [0 0]", buf2[:n3])
	}
}

func TestIncrementalEdits(t *testing.T) {
	lang, err := Language()
	if err != nil {
		t.Fatalf("Language(): %v", err)
	}
	parser := gotreesitter.NewParser(lang)

	initial := []byte("def greet(name: str) -> str:\n    msg = f\"hi {name}\"\n    return msg\n")
	tree, err := parser.Parse(initial)
	if err != nil {
		t.Fatalf("initial parse: %v", err)
	}
	assertNoErrors(t, lang, tree.RootNode(), "initial")

	// Edit 1: replace `hi {name}` with `hello {name!r}` inside the f-string.
	oldSub := []byte("hi {name}")
	newSub := []byte("hello {name!r}")
	idx := bytes.Index(initial, oldSub)
	if idx < 0 {
		t.Fatal("substring not found")
	}
	edited1 := make([]byte, 0, len(initial)-len(oldSub)+len(newSub))
	edited1 = append(edited1, initial[:idx]...)
	edited1 = append(edited1, newSub...)
	edited1 = append(edited1, initial[idx+len(oldSub):]...)

	tree.Edit(gotreesitter.InputEdit{
		StartByte:   uint32(idx),
		OldEndByte:  uint32(idx + len(oldSub)),
		NewEndByte:  uint32(idx + len(newSub)),
		StartPoint:  gotreesitter.Point{Row: 1, Column: uint32(idx - bytes.IndexByte(initial, '\n') - 1)},
		OldEndPoint: gotreesitter.Point{Row: 1, Column: uint32(idx - bytes.IndexByte(initial, '\n') - 1 + len(oldSub))},
		NewEndPoint: gotreesitter.Point{Row: 1, Column: uint32(idx - bytes.IndexByte(initial, '\n') - 1 + len(newSub))},
	})

	incTree1, err := parser.ParseIncremental(edited1, tree)
	if err != nil {
		t.Fatalf("incremental parse 1: %v", err)
	}
	freshTree1, err := parser.Parse(edited1)
	if err != nil {
		t.Fatalf("fresh parse 1: %v", err)
	}
	assertNoErrors(t, lang, incTree1.RootNode(), "inc1")
	if got, want := incTree1.RootNode().SExpr(lang), freshTree1.RootNode().SExpr(lang); got != want {
		t.Fatalf("incremental 1 mismatch:\n got: %s\nwant: %s", got, want)
	}

	// Edit 2: insert an if/else branch at the end of the function body.
	insert := []byte("    if name:\n        return msg\n")
	pos := uint32(len(edited1))
	edited2 := append(append([]byte{}, edited1...), insert...)
	incTree1.Edit(gotreesitter.InputEdit{
		StartByte:   pos,
		OldEndByte:  pos,
		NewEndByte:  pos + uint32(len(insert)),
		StartPoint:  gotreesitter.Point{Row: 3, Column: 0},
		OldEndPoint: gotreesitter.Point{Row: 3, Column: 0},
		NewEndPoint: gotreesitter.Point{Row: 5, Column: 0},
	})

	incTree2, err := parser.ParseIncremental(edited2, incTree1)
	if err != nil {
		t.Fatalf("incremental parse 2: %v", err)
	}
	freshTree2, err := parser.Parse(edited2)
	if err != nil {
		t.Fatalf("fresh parse 2: %v", err)
	}
	assertNoErrors(t, lang, incTree2.RootNode(), "inc2")
	if got, want := incTree2.RootNode().SExpr(lang), freshTree2.RootNode().SExpr(lang); got != want {
		t.Fatalf("incremental 2 mismatch:\n got: %s\nwant: %s", got, want)
	}
}

func TestQueriesCompileAndMatch(t *testing.T) {
	lang, err := Language()
	if err != nil {
		t.Fatalf("Language(): %v", err)
	}

	// Ensure embedded queries stay in sync with ../../queries/.
	for _, tc := range []struct {
		name string
		got  string
	}{
		{"highlights.scm", HighlightQuery()},
		{"locals.scm", LocalsQuery()},
		{"tags.scm", TagsQuery()},
	} {
		disk, err := os.ReadFile(filepath.Join("..", "queries", tc.name))
		if err != nil {
			t.Fatalf("read ../queries/%s: %v", tc.name, err)
		}
		if tc.got != string(disk) {
			t.Fatalf("embedded queries/%s out of sync with ../queries/%s; run `go run ./internal/gen`", tc.name, tc.name)
		}
		if _, err := gotreesitter.NewQuery(tc.got, lang); err != nil {
			t.Fatalf("compile %s: %v", tc.name, err)
		}
	}

	samplePath := filepath.Join("..", "..", "..", "editors", "vscode", "sample.al")
	src, err := os.ReadFile(samplePath)
	if err != nil {
		t.Fatalf("read %s: %v", samplePath, err)
	}
	parser := gotreesitter.NewParser(lang)
	tree, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parse sample.al: %v", err)
	}

	hq, err := gotreesitter.NewQuery(HighlightQuery(), lang)
	if err != nil {
		t.Fatalf("NewQuery highlights: %v", err)
	}
	if matches := hq.Execute(tree); len(matches) == 0 {
		t.Fatal("expected highlight query matches on sample.al, got 0")
	}

	tq, err := gotreesitter.NewQuery(TagsQuery(), lang)
	if err != nil {
		t.Fatalf("NewQuery tags: %v", err)
	}
	if matches := tq.Execute(tree); len(matches) == 0 {
		t.Fatal("expected tags query matches on sample.al, got 0")
	}
}

var tsSpanRe = regexp.MustCompile(`\s*\[\d+,\s*\d+\]\s*-\s*\[\d+,\s*\d+\]`)
var tsFieldRe = regexp.MustCompile(`\b[A-Za-z_][A-Za-z0-9_]*:\s+`)
var wsRe = regexp.MustCompile(`\s+`)

func normalizeTreeSitterSExpr(raw string) string {
	s := tsSpanRe.ReplaceAllString(raw, "")
	s = tsFieldRe.ReplaceAllString(s, "")
	s = wsRe.ReplaceAllString(strings.TrimSpace(s), " ")
	s = strings.ReplaceAll(s, " )", ")")
	return s
}

func findTreeSitterCLI() string {
	if p, err := exec.LookPath("tree-sitter"); err == nil {
		return p
	}
	candidate := "/home/draco/.cargo/bin/tree-sitter"
	if _, err := os.Stat(candidate); err == nil {
		return candidate
	}
	return ""
}

func TestCParityWithTreeSitterCLI(t *testing.T) {
	tsBin := findTreeSitterCLI()
	if tsBin == "" {
		t.Skip("tree-sitter CLI not found")
	}

	lang, err := Language()
	if err != nil {
		t.Fatalf("Language(): %v", err)
	}
	parser := gotreesitter.NewParser(lang)
	grammarDir, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("abs grammar dir: %v", err)
	}

	for _, f := range collectSampleFiles(t) {
		absFile, err := filepath.Abs(f)
		if err != nil {
			t.Fatalf("abs %s: %v", f, err)
		}
		src, err := os.ReadFile(absFile)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}

		goTree, err := parser.Parse(src)
		if err != nil {
			t.Fatalf("go parse %s: %v", f, err)
		}
		assertNoErrors(t, lang, goTree.RootNode(), f)

		cmd := exec.Command(tsBin, "parse", absFile)
		cmd.Dir = grammarDir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("tree-sitter parse %s failed: %v\n%s", f, err, out)
		}

		cSExpr := normalizeTreeSitterSExpr(string(out))
		goSExpr := normalizeTreeSitterSExpr(goTree.RootNode().SExpr(lang))
		if goSExpr != cSExpr {
			t.Fatalf("%s S-expression parity mismatch:\n  Go: %s\n   C: %s", f, goSExpr, cSExpr)
		}
	}
}

func TestCParitySnippetsWithTreeSitterCLI(t *testing.T) {
	tsBin := findTreeSitterCLI()
	if tsBin == "" {
		t.Skip("tree-sitter CLI not found")
	}

	lang, err := Language()
	if err != nil {
		t.Fatalf("Language(): %v", err)
	}
	parser := gotreesitter.NewParser(lang)
	grammarDir, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("abs grammar dir: %v", err)
	}

	snippets := []struct {
		name string
		src  string
	}{
		{"tabs_4col", "def f():\n\tif True:\n\t    x = 1\n    y = 2\n"},
		{"eof_no_newline", "def f():\n    if True:\n        x = 1"},
		{"blank_before_elif_else_except", "if a:\n    1\n\nelif b:\n    2\n\nelse:\n    3\n\ntry:\n    x()\n\nexcept e:\n    y(e)\n"},
		{"await_soft_keyword", "a = await job\nb = await [job]\nc = await(job, timeout=5)\nd = await - 1\n"},
		{"fstring_templates", "s = f\"\"\"\n    {for k, v in items(d)}\n    {if v}\n    - {k!r}: {{ok}} {d['x']} {d[\"y\"]}\n    {elif k}\n    - {k}\n    {else}\n    - none\n    {end}\n    {end}\n    \"\"\"\n"},
		{"raw_and_concat", "r = r\"C:\\raw\\\"\ns = \"a\" f\"{b}\"\n"},
		{"backslash_continuation", "def f():\n    x = 1\n\\\n    y = 2\n"},
	}

	tmpDir := t.TempDir()
	for _, tc := range snippets {
		t.Run(tc.name, func(t *testing.T) {
			src := []byte(tc.src)
			goTree, err := parser.Parse(src)
			if err != nil {
				t.Fatalf("go parse: %v", err)
			}
			assertNoErrors(t, lang, goTree.RootNode(), tc.name)

			p := filepath.Join(tmpDir, tc.name+".al")
			if err := os.WriteFile(p, src, 0o644); err != nil {
				t.Fatalf("write temp: %v", err)
			}
			cmd := exec.Command(tsBin, "parse", p)
			cmd.Dir = grammarDir
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("tree-sitter parse failed: %v\n%s", err, out)
			}

			cSExpr := normalizeTreeSitterSExpr(string(out))
			goSExpr := normalizeTreeSitterSExpr(goTree.RootNode().SExpr(lang))
			if goSExpr != cSExpr {
				t.Fatalf("parity mismatch:\n  Go: %s\n   C: %s", goSExpr, cSExpr)
			}
		})
	}
}
