// Copyright 2026 The Alang Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package lang

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/agentlanguage/alang/internal/llm"
)

func fsFixture(t *testing.T) (dir string, in *Interp) {
	t.Helper()
	dir = t.TempDir()
	files := map[string]string{
		"README.md":           "# demo\nline two\nline three\n",
		"src/main.go":         "package main\n\nfunc main() {\n\t// TODO: work\n}\n",
		"src/util/strings.go": "package util\n// TODO: more\n",
		"node_modules/x.js":   "// TODO: ignored\n",
		"blob.bin":            "a\x00b",
	}
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	in = New(nil)
	t.Cleanup(func() { in.Close() })
	in.Globals.Set("dir", dir)
	return dir, in
}

func TestFSRead(t *testing.T) {
	dir, in := fsFixture(t)
	eval(t, in, `files = fs(dir)`)
	for src, want := range map[string]string{
		`[t.name for t in files.tools]`:                            `["read_file", "list_dir", "find_files", "grep"]`,
		`files.read_file("README.md")`:                             `"# demo\nline two\nline three\n"`,
		`files.read_file("README.md", 2, 2)`:                       `"line two\n"`,
		`files.read_file("src/../README.md", start_line=3)`:        `"line three\n"`,
		`files.read_file(dir + "/README.md", end_line=1)`:          `"# demo\n"`,
		`files.list_dir()`:                                         `["README.md", "blob.bin", "node_modules/", "src/"]`,
		`files.list_dir("src")`:                                    `["main.go", "util/"]`,
		`files.find_files("*.go")`:                                 `["src/main.go", "src/util/strings.go"]`,
		`files.find_files("src/*.go")`:                             `["src/main.go"]`,
		`files.find_files("*.js")`:                                 `[]`,
		`files.grep("TODO")`:                                       `["src/main.go:4: // TODO: work", "src/util/strings.go:2: // TODO: more"]`,
		`files.grep("TODO", path="src/util")`:                      `["src/util/strings.go:2: // TODO: more"]`,
		`files.grep("^line", glob="*.md")`:                         `["README.md:2: line two", "README.md:3: line three"]`,
		`files.only("read_file", "grep") |> map(lambda t: t.name)`: `["read_file", "grep"]`,
		`type(files)`:                                              `"toolset"`,
	} {
		if got := Repr(eval(t, in, src)); got != want {
			t.Errorf("%s = %s, want %s", src, got, want)
		}
	}
	if err := os.Symlink("/etc", filepath.Join(dir, "escape")); err != nil {
		t.Fatal(err)
	}
	for src, want := range map[string]string{
		`files.read_file("../secret")`:    "outside the root",
		`files.read_file("/etc/hosts")`:   "outside the root",
		`files.read_file("escape/hosts")`: "escapes",
		`files.read_file("blob.bin")`:     "binary file",
		`files.read_file("missing.txt")`:  "no such file",
		`files.write_file("x", "y")`:      "no attribute",
		`files.read_file()`:               "missing required argument path",
		`files.read_file("a", path="b")`:  "multiple values",
		`fs(dir + "/nope")`:               "no such file",
	} {
		_, err := in.Eval(context.Background(), src)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", src, err, want)
		}
	}
}

func TestFSWrite(t *testing.T) {
	dir, in := fsFixture(t)
	eval(t, in, `files = fs(dir, write=True)`)
	if v := eval(t, in, `files.write_file("out/notes/a.txt", "one two two")`); v != "wrote 11 bytes to out/notes/a.txt" {
		t.Errorf("write_file = %v", v)
	}
	if v := eval(t, in, `files.edit_file("out/notes/a.txt", "one", "1")`); v != "replaced 1 occurrence(s) in out/notes/a.txt" {
		t.Errorf("edit_file = %v", v)
	}
	if _, err := in.Eval(context.Background(), `files.edit_file("out/notes/a.txt", "two", "2")`); err == nil || !strings.Contains(err.Error(), "occurs 2 times") {
		t.Errorf("ambiguous edit: %v", err)
	}
	if _, err := in.Eval(context.Background(), `files.edit_file("out/notes/a.txt", "three", "3")`); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("missing edit: %v", err)
	}
	eval(t, in, `files.edit_file("out/notes/a.txt", "two", "2", replace_all=True)`)
	if b, _ := os.ReadFile(filepath.Join(dir, "out/notes/a.txt")); string(b) != "1 2 2" {
		t.Errorf("file = %q", b)
	}
	eval(t, in, `fs(dir + "/new/out", write=True).write_file("a.txt", "x")`)
	if b, _ := os.ReadFile(filepath.Join(dir, "new/out/a.txt")); string(b) != "x" {
		t.Errorf("write=True did not create the root: %q", b)
	}
	if _, err := in.Eval(context.Background(), `files.write_file("../x.txt", "no")`); err == nil {
		t.Error("write outside the root succeeded")
	}
}

func TestFSAgent(t *testing.T) {
	_, in := fsFixture(t)
	var log []llm.Request
	var mu sync.Mutex
	in.LLM = fakeLLM(&log, &mu)
	eval(t, in, `
reader = agent(tools=[fs(dir)])
editor = agent(tools=[fs(dir, write=True).only("edit_file")], approver=lambda req: True)
`)
	if v := eval(t, in, `reader('call grep {"pattern": "TODO", "glob": "*.go"}')`); !strings.Contains(Str(v), "src/main.go:4: // TODO: work") {
		t.Errorf("grep via agent: %v", v)
	}
	if v := eval(t, in, `reader('call read_file {"path": "README.md", "start_line": 2, "end_line": 2}')`); v != "tool said: line two\n" {
		t.Errorf("read_file via agent: %q", v)
	}
	if _, err := in.Eval(context.Background(), `reader('call write_file {}')`); err == nil || !strings.Contains(err.Error(), "no tool write_file") {
		t.Errorf("read-only agent got write_file: %v", err)
	}
	if v := eval(t, in, `editor('call edit_file {"path": "README.md", "old_text": "demo", "new_text": "DEMO"}')`); v != "tool said: replaced 1 occurrence(s) in README.md" {
		t.Errorf("edit via agent: %v", v)
	}
	if len(log[0].Tools) != 4 || len(log[len(log)-1].Tools) != 1 {
		t.Errorf("tool counts: %d, %d", len(log[0].Tools), len(log[len(log)-1].Tools))
	}
}
