package lang

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

// Run runs a program. A program is a folder: path names the folder, or any
// .al file in it, and every .al file in the folder (not subfolders) runs as
// one unit, as with load.
func (in *Interp) Run(ctx context.Context, path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	dir := path
	if !info.IsDir() {
		if filepath.Ext(path) != ".al" {
			return fmt.Errorf("%s is not an .al file or a folder", path)
		}
		dir = filepath.Dir(path)
	}
	files, err := alFiles(dir)
	if err != nil {
		return err
	}
	return in.loadFolder(ctx, files)
}

// alFiles lists the .al files directly in dir, sorted by name.
func alFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".al") {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no .al files in %s", dir)
	}
	return files, nil
}

// markRunning records files as being evaluated and returns a function that
// clears them. Files already running are left alone.
func (in *Interp) markRunning(files []string) func() {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.running == nil {
		in.running = map[string]bool{}
	}
	var added []string
	for _, f := range files {
		if abs, err := filepath.Abs(f); err == nil && !in.running[abs] {
			in.running[abs] = true
			added = append(added, abs)
		}
	}
	return func() {
		in.mu.Lock()
		defer in.mu.Unlock()
		for _, abs := range added {
			delete(in.running, abs)
		}
	}
}

func (in *Interp) isRunning(path string) bool {
	abs, err := filepath.Abs(path)
	in.mu.Lock()
	defer in.mu.Unlock()
	return err == nil && in.running[abs]
}

// loadFolder evaluates several files as one unit, the way Go treats the
// files of a package: every file is parsed first, and top-level statements
// then run in dependency order, so a file may use names defined in any other
// file regardless of file order. A statement runs after the statements that
// define the names it uses, including names used inside the functions it
// calls; otherwise file order is kept. Statements that depend on each other
// in a cycle (mutually recursive functions, say) keep their file order.
// Files that are already running (a folder being loaded, such as the
// program's own) are skipped, so loading a folder twice is harmless.
func (in *Interp) loadFolder(ctx context.Context, files []string) error {
	files = slices.DeleteFunc(slices.Clone(files), in.isRunning)
	done := in.markRunning(files)
	defer done()
	type unit struct {
		file string
		stmt Stmt
	}
	var units []unit
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		prog, err := Parse(string(src))
		if err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
		for _, s := range prog {
			units = append(units, unit{f, s})
		}
	}
	stmts := make([]Stmt, len(units))
	for i, u := range units {
		stmts[i] = u.stmt
	}
	for _, i := range initOrder(stmts) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := in.exec(ctx, in.Globals, units[i].stmt); err != nil {
			var ret *returnSignal
			if errors.As(err, &ret) {
				err = errorf(ret.pos, "'return' outside function")
			}
			return fmt.Errorf("%s: %w", units[i].file, err)
		}
	}
	return nil
}

// initOrder returns the indexes of stmts in the order they should run:
// a statement comes after every other statement that defines a name it
// refers to, and ties keep the original order.
func initOrder(stmts []Stmt) []int {
	definers := map[string][]int{}
	for i, s := range stmts {
		for _, name := range defines(s) {
			definers[name] = append(definers[name], i)
		}
	}
	deps := make([][]int, len(stmts))
	for i, s := range stmts {
		for name := range uses(s) {
			for _, j := range definers[name] {
				if j != i {
					deps[i] = append(deps[i], j)
				}
			}
		}
	}

	// Group statements into strongly connected components (Tarjan), then
	// emit components in dependency order, earliest statement first.
	n := len(stmts)
	index, low, comp := make([]int, n), make([]int, n), make([]int, n)
	for i := range index {
		index[i] = -1
	}
	var stack []int
	onStack := make([]bool, n)
	next, ncomp := 0, 0
	var connect func(v int)
	connect = func(v int) {
		index[v], low[v] = next, next
		next++
		stack = append(stack, v)
		onStack[v] = true
		for _, w := range deps[v] {
			if index[w] < 0 {
				connect(w)
				low[v] = min(low[v], low[w])
			} else if onStack[w] {
				low[v] = min(low[v], index[w])
			}
		}
		if low[v] == index[v] {
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				onStack[w] = false
				comp[w] = ncomp
				if w == v {
					break
				}
			}
			ncomp++
		}
	}
	for v := range n {
		if index[v] < 0 {
			connect(v)
		}
	}

	members := make([][]int, ncomp) // in original order
	for v := range n {
		members[comp[v]] = append(members[comp[v]], v)
	}
	waiting := make([]int, ncomp) // unmet dependencies on other components
	dependents := make([][]int, ncomp)
	for v := range n {
		seen := map[int]bool{}
		for _, w := range deps[v] {
			if cv, cw := comp[v], comp[w]; cv != cw && !seen[cw] {
				seen[cw] = true
				waiting[cv]++
				dependents[cw] = append(dependents[cw], cv)
			}
		}
	}
	var ready []int // components with no unmet dependencies
	for c := range ncomp {
		if waiting[c] == 0 {
			ready = append(ready, c)
		}
	}
	order := make([]int, 0, n)
	for len(ready) > 0 {
		// run the ready component whose first statement comes earliest
		best := 0
		for k, c := range ready {
			if members[c][0] < members[ready[best]][0] {
				best = k
			}
		}
		c := ready[best]
		ready = slices.Delete(ready, best, best+1)
		order = append(order, members[c]...)
		for _, d := range dependents[c] {
			if waiting[d]--; waiting[d] == 0 {
				ready = append(ready, d)
			}
		}
	}
	return order
}

// defines returns the global names a top-level statement binds. if, for and
// try don't create a scope, so names bound inside them count too.
func defines(s Stmt) []string {
	switch s := s.(type) {
	case *Assign:
		return s.Targets
	case *Def:
		return []string{s.Name}
	case *ForStmt:
		return append(slices.Clone(s.Vars), definesAll(s.Body)...)
	case *IfStmt:
		var names []string
		for _, b := range s.Blocks {
			names = append(names, definesAll(b)...)
		}
		return names
	case *TryStmt:
		names := definesAll(s.Body)
		if s.Name != "" {
			names = append(names, s.Name)
		}
		return append(names, definesAll(s.Handler)...)
	}
	return nil
}

func definesAll(stmts []Stmt) []string {
	var names []string
	for _, s := range stmts {
		names = append(names, defines(s)...)
	}
	return names
}

var identType = reflect.TypeOf(&Ident{})

// uses returns every name a statement refers to, including inside function
// bodies and templates. It over-approximates (a local that shares a global's
// name counts), which can only add ordering constraints.
func uses(s Stmt) map[string]bool {
	names := map[string]bool{}
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Pointer:
			if v.IsNil() {
				return
			}
			if v.Type() == identType {
				names[v.Interface().(*Ident).Name] = true
				return
			}
			walk(v.Elem())
		case reflect.Interface:
			if !v.IsNil() {
				walk(v.Elem())
			}
		case reflect.Struct:
			for i := range v.NumField() {
				walk(v.Field(i))
			}
		case reflect.Slice:
			for i := range v.Len() {
				walk(v.Index(i))
			}
		}
	}
	walk(reflect.ValueOf(s))
	return names
}
