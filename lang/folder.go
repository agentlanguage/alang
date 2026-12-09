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
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
// a statement comes after the statement that defines each global name it
// refers to, and ties keep the original order. When several statements
// define a name, a use depends on the nearest earlier definition, or on the
// later ones if there is none (and none in the statement itself).
func initOrder(stmts []Stmt) []int {
	definers := map[string][]int{} // in increasing order
	for i, s := range stmts {
		for _, name := range defines(s) {
			if d := definers[name]; len(d) == 0 || d[len(d)-1] != i {
				definers[name] = append(d, i)
			}
		}
	}
	deps := make([][]int, len(stmts))
	for i, s := range stmts {
		for name := range uses(s) {
			defs := definers[name]
			k, self := slices.BinarySearch(defs, i) // defs[:k] come before i
			switch {
			case k > 0:
				deps[i] = append(deps[i], defs[k-1])
			case !self:
				deps[i] = append(deps[i], defs...)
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

// uses returns the global names a top-level statement refers to, including
// inside the functions, lambdas and templates it contains. Names bound
// locally (parameters, and names assigned in a function body, as in Python;
// comprehension and template loop variables) don't count.
func uses(s Stmt) map[string]bool {
	u := usesWalker{names: map[string]bool{}}
	u.stmt(s, nil)
	return u.names
}

type usesWalker struct{ names map[string]bool }

// scope is the set of local names visible at a point; nil at top level.
type scope map[string]bool

func (sc scope) with(names ...string) scope {
	out := scope{}
	for n := range sc {
		out[n] = true
	}
	for _, n := range names {
		out[n] = true
	}
	return out
}

func (u usesWalker) stmts(ss []Stmt, sc scope) {
	for _, s := range ss {
		u.stmt(s, sc)
	}
}

func (u usesWalker) stmt(s Stmt, sc scope) {
	switch s := s.(type) {
	case *ExprStmt:
		u.expr(s.X, sc)
	case *Assign:
		u.expr(s.Value, sc)
	case *Return:
		u.expr(s.Value, sc)
	case *IfStmt:
		for _, c := range s.Conds {
			u.expr(c, sc)
		}
		for _, b := range s.Blocks {
			u.stmts(b, sc)
		}
	case *ForStmt:
		u.expr(s.Iter, sc)
		u.stmts(s.Body, sc)
	case *TryStmt:
		u.stmts(s.Body, sc)
		u.stmts(s.Handler, sc)
	case *Def:
		for _, d := range s.Decorators {
			u.expr(d, sc)
		}
		u.function(s.Params, sc, func(inner scope) {
			inner = inner.with(definesAll(s.Body)...)
			u.stmts(s.Body, inner)
		})
	}
}

// function walks parameter defaults in the outer scope and the body in a
// scope that also holds the parameters.
func (u usesWalker) function(params []Param, sc scope, body func(scope)) {
	var names []string
	for _, p := range params {
		u.expr(p.Default, sc)
		names = append(names, p.Name)
	}
	body(sc.with(names...))
}

func (u usesWalker) expr(e Expr, sc scope) {
	switch e := e.(type) {
	case *Ident:
		if !sc[e.Name] {
			u.names[e.Name] = true
		}
	case *FString:
		u.tmpl(e.Parts, sc)
	case *ListLit:
		for _, x := range e.Elems {
			u.expr(x, sc)
		}
	case *DictLit:
		for _, en := range e.Entries {
			u.expr(en.Key, sc)
			u.expr(en.Value, sc)
		}
	case *Comprehension:
		u.expr(e.Iter, sc)
		inner := sc.with(e.Vars...)
		u.expr(e.Key, inner)
		u.expr(e.Elem, inner)
		for _, c := range e.Conds {
			u.expr(c, inner)
		}
	case *Spread:
		u.expr(e.X, sc)
	case *Unary:
		u.expr(e.X, sc)
	case *Binary:
		u.expr(e.L, sc)
		u.expr(e.R, sc)
	case *Ternary:
		u.expr(e.Cond, sc)
		u.expr(e.Then, sc)
		u.expr(e.Else, sc)
	case *Lambda:
		u.function(e.Params, sc, func(inner scope) { u.expr(e.Body, inner) })
	case *Call:
		u.expr(e.Fn, sc)
		for _, a := range e.Args {
			u.expr(a.Value, sc)
		}
	case *Attr:
		u.expr(e.X, sc)
	case *Index:
		u.expr(e.X, sc)
		u.expr(e.Index, sc)
	case *Slice:
		u.expr(e.X, sc)
		u.expr(e.Lo, sc)
		u.expr(e.Hi, sc)
		u.expr(e.Step, sc)
	case *Pipe:
		u.expr(e.L, sc)
		u.expr(e.R, sc)
	case *Spawn:
		u.expr(e.X, sc)
	}
}

func (u usesWalker) tmpl(parts []TmplPart, sc scope) {
	for _, p := range parts {
		switch p := p.(type) {
		case TmplExpr:
			u.expr(p.X, sc)
		case TmplFor:
			u.expr(p.Iter, sc)
			u.tmpl(p.Body, sc.with(p.Vars...))
		case TmplIf:
			for _, c := range p.Conds {
				u.expr(c, sc)
			}
			for _, b := range p.Bodies {
				u.tmpl(b, sc)
			}
		}
	}
}
