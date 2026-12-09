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
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	fsMaxRead    = 256 << 10 // bytes returned by read_file
	fsMaxGrep    = 1 << 20   // larger files are skipped by grep
	fsMaxFind    = 500
	fsMaxMatches = 200
)

// fsSkipDirs are not descended into by find_files and grep.
var fsSkipDirs = map[string]bool{".git": true, "node_modules": true}

// newFS returns the filesystem toolset for fs(root=".", write=False).
// Every path is confined to root (via os.Root, so neither ".." nor
// symlinks can escape it). Write tools are only included with write=True,
// which also creates root if it doesn't exist.
func (in *Interp) newFS(args []Value, kw *Dict) (*Toolset, error) {
	if err := nargs("fs", args, 0, 1); err != nil {
		return nil, err
	}
	dir := Str(kwArg(kw, "root", "."))
	if len(args) == 1 {
		dir = Str(args[0])
	}
	write := truthy(kwArg(kw, "write", false))
	if write {
		// a writable root, such as an output directory, may not exist yet
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	in.addCloser(root)
	f := &fsTools{root: root}
	for _, d := range []string{dir, root.Name()} {
		if abs, err := filepath.Abs(d); err == nil {
			f.abs = append(f.abs, abs)
			if real, err := filepath.EvalSymlinks(abs); err == nil && real != abs {
				f.abs = append(f.abs, real)
			}
		}
	}

	ts := newToolset("fs")
	ts.add(nativeTool("read_file", "Read a text file. Optionally only lines start_line to end_line (1-based, inclusive).", []ToolParam{
		{Name: "path", Type: "string", Description: "file path, relative to the root", Required: true},
		{Name: "start_line", Type: "integer", Description: "first line to return"},
		{Name: "end_line", Type: "integer", Description: "last line to return"},
	}, f.readFile), "")
	ts.add(nativeTool("list_dir", "List a directory. Subdirectories end with a slash.", []ToolParam{
		{Name: "path", Type: "string", Description: "directory, relative to the root (default: the root)"},
	}, f.listDir), "")
	ts.add(nativeTool("find_files", "Find files whose path or name matches a glob such as *.go or docs/*.md.", []ToolParam{
		{Name: "pattern", Type: "string", Description: "glob pattern", Required: true},
		{Name: "path", Type: "string", Description: "directory to search (default: the root)"},
	}, f.findFiles), "")
	ts.add(nativeTool("grep", "Search file contents with a regular expression. Returns path:line: text matches.", []ToolParam{
		{Name: "pattern", Type: "string", Description: "regular expression (RE2 syntax)", Required: true},
		{Name: "path", Type: "string", Description: "file or directory to search (default: the root)"},
		{Name: "glob", Type: "string", Description: "only search files whose name matches this glob, e.g. *.py"},
	}, f.grep), "")
	if write {
		ts.add(nativeTool("write_file", "Create or overwrite a file with the given content. Parent directories are created.", []ToolParam{
			{Name: "path", Type: "string", Description: "file path, relative to the root", Required: true},
			{Name: "content", Type: "string", Description: "the full new content", Required: true},
		}, f.writeFile), "")
		ts.add(nativeTool("edit_file", "Replace old_text with new_text in a file. old_text must match exactly and, unless replace_all is true, only once.", []ToolParam{
			{Name: "path", Type: "string", Description: "file path, relative to the root", Required: true},
			{Name: "old_text", Type: "string", Description: "exact text to replace", Required: true},
			{Name: "new_text", Type: "string", Description: "replacement text", Required: true},
			{Name: "replace_all", Type: "boolean", Description: "replace every occurrence"},
		}, f.editFile), "")
	}
	for _, t := range ts.tools {
		t.Effect = EffectRead
		if t.Name == "write_file" || t.Name == "edit_file" {
			t.Effect = EffectEdit
		}
	}
	return ts, nil
}

type fsTools struct {
	root *os.Root
	abs  []string // the root's absolute path(s), to accept absolute paths
}

// rel turns p into a clean slash-separated path relative to the root.
func (f *fsTools) rel(p string) (string, error) {
	if p == "" {
		return ".", nil
	}
	if filepath.IsAbs(p) {
		for _, abs := range f.abs {
			if r, err := filepath.Rel(abs, p); err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) {
				return path.Clean(filepath.ToSlash(r)), nil
			}
		}
		return "", fmt.Errorf("%s is outside the root", p)
	}
	r := path.Clean(filepath.ToSlash(p))
	if !fs.ValidPath(r) {
		return "", fmt.Errorf("%s is outside the root", p)
	}
	return r, nil
}

func strArg(args *Dict, name string) string {
	if v, ok := args.m[name]; ok && v != nil {
		return Str(v)
	}
	return ""
}

func intArg(args *Dict, name string) (int, error) {
	switch v := args.m[name].(type) {
	case nil:
		return 0, nil
	case int64:
		return int(v), nil
	case float64:
		return int(v), nil
	}
	return 0, fmt.Errorf("%s must be an integer", name)
}

func isBinary(b []byte) bool {
	return bytes.IndexByte(b[:min(len(b), 8000)], 0) >= 0
}

func (f *fsTools) readFile(_ context.Context, args *Dict) (Value, error) {
	p, err := f.rel(strArg(args, "path"))
	if err != nil {
		return nil, err
	}
	b, err := f.root.ReadFile(p)
	if err != nil {
		return nil, err
	}
	if isBinary(b) {
		return nil, fmt.Errorf("%s is a binary file", p)
	}
	start, err := intArg(args, "start_line")
	if err != nil {
		return nil, err
	}
	end, err := intArg(args, "end_line")
	if err != nil {
		return nil, err
	}
	s := string(b)
	if start > 0 || end > 0 {
		lines := strings.SplitAfter(s, "\n")
		start = max(start, 1)
		if end <= 0 || end > len(lines) {
			end = len(lines)
		}
		if start > end {
			return "", nil
		}
		s = strings.Join(lines[start-1:end], "")
	}
	if len(s) > fsMaxRead {
		s = s[:fsMaxRead] + fmt.Sprintf("\n... truncated (%d bytes total); use start_line/end_line to read more", len(s))
	}
	return s, nil
}

func (f *fsTools) listDir(_ context.Context, args *Dict) (Value, error) {
	p, err := f.rel(strArg(args, "path"))
	if err != nil {
		return nil, err
	}
	entries, err := fs.ReadDir(f.root.FS(), p)
	if err != nil {
		return nil, err
	}
	out := make([]Value, len(entries))
	for i, e := range entries {
		name := e.Name()
		if e.IsDir() {
			name += "/"
		}
		out[i] = name
	}
	return NewList(out...), nil
}

var errFSLimit = errors.New("limit reached")

// walk calls fn for each regular file under dir, skipping fsSkipDirs.
func (f *fsTools) walk(ctx context.Context, dir string, fn func(p string) error) error {
	err := fs.WalkDir(f.root.FS(), dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == dir {
				return err
			}
			return nil // unreadable entries are skipped
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() {
			if p != dir && fsSkipDirs[d.Name()] {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		return fn(p)
	})
	if errors.Is(err, errFSLimit) {
		return nil
	}
	return err
}

func (f *fsTools) findFiles(ctx context.Context, args *Dict) (Value, error) {
	pattern := strArg(args, "pattern")
	if _, err := path.Match(pattern, ""); err != nil {
		return nil, fmt.Errorf("bad pattern %q", pattern)
	}
	dir, err := f.rel(strArg(args, "path"))
	if err != nil {
		return nil, err
	}
	var out []Value
	err = f.walk(ctx, dir, func(p string) error {
		full, _ := path.Match(pattern, p)
		base, _ := path.Match(pattern, path.Base(p))
		if full || base {
			if len(out) == fsMaxFind {
				out = append(out, fmt.Sprintf("... more than %d files; narrow the pattern or path", fsMaxFind))
				return errFSLimit
			}
			out = append(out, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return NewList(out...), nil
}

func (f *fsTools) grep(ctx context.Context, args *Dict) (Value, error) {
	re, err := regexp.Compile(strArg(args, "pattern"))
	if err != nil {
		return nil, err
	}
	glob := strArg(args, "glob")
	if _, err := path.Match(glob, ""); err != nil {
		return nil, fmt.Errorf("bad glob %q", glob)
	}
	dir, err := f.rel(strArg(args, "path"))
	if err != nil {
		return nil, err
	}
	var out []Value
	err = f.walk(ctx, dir, func(p string) error {
		if glob != "" {
			if ok, _ := path.Match(glob, path.Base(p)); !ok {
				return nil
			}
		}
		if info, err := f.root.Stat(p); err != nil || info.Size() > fsMaxGrep {
			return nil
		}
		b, err := f.root.ReadFile(p)
		if err != nil || isBinary(b) {
			return nil
		}
		for i, line := range strings.Split(string(b), "\n") {
			if !re.MatchString(line) {
				continue
			}
			if len(out) == fsMaxMatches {
				out = append(out, fmt.Sprintf("... more than %d matches; narrow the pattern or path", fsMaxMatches))
				return errFSLimit
			}
			out = append(out, fmt.Sprintf("%s:%d: %s", p, i+1, strings.TrimSpace(line)))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return NewList(out...), nil
}

func (f *fsTools) writeFile(_ context.Context, args *Dict) (Value, error) {
	p, err := f.rel(strArg(args, "path"))
	if err != nil {
		return nil, err
	}
	content := strArg(args, "content")
	if dir := path.Dir(p); dir != "." {
		if err := f.root.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	if err := f.root.WriteFile(p, []byte(content), 0o644); err != nil {
		return nil, err
	}
	return fmt.Sprintf("wrote %d bytes to %s", len(content), p), nil
}

func (f *fsTools) editFile(_ context.Context, args *Dict) (Value, error) {
	p, err := f.rel(strArg(args, "path"))
	if err != nil {
		return nil, err
	}
	oldText, newText := strArg(args, "old_text"), strArg(args, "new_text")
	if oldText == "" {
		return nil, fmt.Errorf("old_text must not be empty")
	}
	b, err := f.root.ReadFile(p)
	if err != nil {
		return nil, err
	}
	s := string(b)
	n := strings.Count(s, oldText)
	switch {
	case n == 0:
		return nil, fmt.Errorf("old_text not found in %s", p)
	case n > 1 && !truthy(args.m["replace_all"]):
		return nil, fmt.Errorf("old_text occurs %d times in %s; add context to make it unique or set replace_all", n, p)
	}
	if err := f.root.WriteFile(p, []byte(strings.ReplaceAll(s, oldText, newText)), 0o644); err != nil {
		return nil, err
	}
	return fmt.Sprintf("replaced %d occurrence(s) in %s", n, p), nil
}
