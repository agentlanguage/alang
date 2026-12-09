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
	"io"
	"math"
	"os"
	"sort"
	"strings"
	"sync"

	"github.com/agentlanguage/alang/internal/llm"
)

// Env is a lexical scope.
type Env struct {
	mu     sync.RWMutex
	vars   map[string]Value
	parent *Env
}

func NewEnv(parent *Env) *Env { return &Env{vars: map[string]Value{}, parent: parent} }

func (e *Env) Get(name string) (Value, bool) {
	for s := e; s != nil; s = s.parent {
		s.mu.RLock()
		v, ok := s.vars[name]
		s.mu.RUnlock()
		if ok {
			return v, true
		}
	}
	return nil, false
}

func (e *Env) Set(name string, v Value) {
	e.mu.Lock()
	e.vars[name] = v
	e.mu.Unlock()
}

// Names returns the names defined directly in this scope, sorted.
func (e *Env) Names() []string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	names := make([]string, 0, len(e.vars))
	for k := range e.vars {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// Callable is implemented by every value that can be called.
type Callable interface {
	Call(ctx context.Context, args []Value, kw *Dict) (Value, error)
}

// Attrs is implemented by objects that expose attributes.
type Attrs interface {
	Attr(name string) (Value, bool)
}

// Event describes something an agent did; it is passed to Interp.Trace.
type Event struct {
	Agent        string
	Run          int64  // tells concurrent runs of the same agent apart
	PermissionID string // the request's UUID, for EventPermission
	llm.Event
}

// Interp holds interpreter state shared by a session.
type Interp struct {
	Builtins *Env
	Globals  *Env
	Out      io.Writer
	Err      io.Writer
	LLM      llm.Provider
	Trace    func(Event) // optional; called for agent tool calls
	Model    string      // default model for agents

	// Approve decides tool calls that need a person's approval (see
	// permission.go) for agents without their own approver. It gets the
	// request dict and returns what an approver returns. If nil, such
	// calls are denied.
	Approve func(ctx context.Context, req *Dict) (Value, error)
	// AllowBypass lets agents use permissions="bypass".
	AllowBypass bool

	mu      sync.Mutex
	closers []io.Closer
	running map[string]bool // absolute paths of files being evaluated
	outMu   sync.Mutex      // serializes print from concurrent tasks
}

// New returns an interpreter wired to the given model provider.
func New(provider llm.Provider) *Interp {
	in := &Interp{Out: os.Stdout, Err: os.Stderr, LLM: provider, Model: llm.DefaultModel}
	in.Builtins = NewEnv(nil)
	in.Globals = NewEnv(in.Builtins)
	in.installBuiltins()
	return in
}

// Close releases resources such as MCP server connections.
func (in *Interp) Close() error {
	in.mu.Lock()
	defer in.mu.Unlock()
	var errs []error
	for _, c := range in.closers {
		errs = append(errs, c.Close())
	}
	in.closers = nil
	return errors.Join(errs...)
}

func (in *Interp) addCloser(c io.Closer) {
	in.mu.Lock()
	in.closers = append(in.closers, c)
	in.mu.Unlock()
}

// Eval parses and runs src in the global scope. If the last statement is
// an expression, Eval returns its value, for the REPL and playground to
// show; otherwise it returns None.
func (in *Interp) Eval(ctx context.Context, src string) (Value, error) {
	prog, err := Parse(src)
	if err != nil {
		return nil, err
	}
	v, err := in.execBlock(ctx, in.Globals, prog)
	var ret *returnSignal
	if errors.As(err, &ret) {
		return nil, errorf(ret.pos, "'return' outside function")
	}
	return v, err
}

type returnSignal struct {
	pos   Pos
	value Value
}

func (r *returnSignal) Error() string { return "return" }

// catchable reports whether `except` may handle err. Cancellation, exit()
// and return are not errors in the program's sense, so they pass through.
func catchable(ctx context.Context, err error) bool {
	var exit *ExitError
	var ret *returnSignal
	return ctx.Err() == nil && !errors.As(err, &exit) && !errors.As(err, &ret)
}

func (in *Interp) execBlock(ctx context.Context, env *Env, stmts []Stmt) (Value, error) {
	var last Value
	for _, s := range stmts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		v, err := in.exec(ctx, env, s)
		if err != nil {
			return nil, err
		}
		last = v
	}
	return last, nil
}

func (in *Interp) exec(ctx context.Context, env *Env, s Stmt) (Value, error) {
	switch s := s.(type) {
	case *ExprStmt:
		return in.eval(ctx, env, s.X)
	case *Assign:
		v, err := in.eval(ctx, env, s.Value)
		if err != nil {
			return nil, err
		}
		return nil, in.bind(env, s.Pos, s.Targets, v)
	case *Return:
		var v Value
		if s.Value != nil {
			var err error
			if v, err = in.eval(ctx, env, s.Value); err != nil {
				return nil, err
			}
		}
		return nil, &returnSignal{pos: s.Pos, value: v}
	case *Pass:
		return nil, nil
	case *IfStmt:
		for i, c := range s.Conds {
			cv, err := in.eval(ctx, env, c)
			if err != nil {
				return nil, err
			}
			if truthy(cv) {
				_, err := in.execBlock(ctx, env, s.Blocks[i])
				return nil, err
			}
		}
		if len(s.Blocks) > len(s.Conds) {
			_, err := in.execBlock(ctx, env, s.Blocks[len(s.Conds)])
			return nil, err
		}
		return nil, nil
	case *ForStmt:
		iv, err := in.eval(ctx, env, s.Iter)
		if err != nil {
			return nil, err
		}
		err = forEach(ctx, iv, func(it Value) error {
			if err := in.bind(env, s.Pos, s.Vars, it); err != nil {
				return err
			}
			_, err := in.execBlock(ctx, env, s.Body)
			return err
		})
		if err != nil {
			var le *Error
			var ret *returnSignal
			if !errors.As(err, &le) && !errors.As(err, &ret) && !errors.Is(err, context.Canceled) {
				return nil, wrapErr(s.Pos, err)
			}
			return nil, err
		}
		return nil, nil
	case *TryStmt:
		_, err := in.execBlock(ctx, env, s.Body)
		if err == nil || !catchable(ctx, err) {
			return nil, err
		}
		if s.Name != "" {
			env.Set(s.Name, Message(err))
		}
		_, err = in.execBlock(ctx, env, s.Handler)
		return nil, err
	case *Def:
		var v Value
		fn, err := in.makeFunction(ctx, env, s.Name, s.Params, s.Body, nil, s.Doc)
		if err != nil {
			return nil, err
		}
		v = fn
		for i := len(s.Decorators) - 1; i >= 0; i-- {
			d, err := in.eval(ctx, env, s.Decorators[i])
			if err != nil {
				return nil, err
			}
			if v, err = in.call(ctx, s.Pos, d, []Value{v}, nil); err != nil {
				return nil, err
			}
		}
		env.Set(s.Name, v)
		return nil, nil
	}
	return nil, errorf(s.P(), "unknown statement %T", s)
}

func (in *Interp) bind(env *Env, pos Pos, names []string, v Value) error {
	if len(names) == 1 {
		if n, ok := v.(autoNamer); ok {
			n.autoName(names[0])
		}
		env.Set(names[0], v)
		return nil
	}
	items, err := iterate(v)
	if err != nil || len(items) != len(names) {
		return errorf(pos, "cannot unpack %s into %d names", typeName(v), len(names))
	}
	for i, n := range names {
		env.Set(n, items[i])
	}
	return nil
}

func (in *Interp) makeFunction(ctx context.Context, env *Env, name string, params []Param, body []Stmt, expr Expr, doc string) (*Function, error) {
	fn := &Function{Name: name, Params: params, Body: body, Expr: expr, Doc: doc, Env: env, in: in}
	fn.Defaults = make([]Value, len(params))
	for i, p := range params {
		if p.Default != nil {
			v, err := in.eval(ctx, env, p.Default)
			if err != nil {
				return nil, err
			}
			fn.Defaults[i] = v
		}
	}
	return fn, nil
}

func (in *Interp) eval(ctx context.Context, env *Env, x Expr) (Value, error) {
	switch x := x.(type) {
	case *Lit:
		return x.Value, nil
	case *Ident:
		v, ok := env.Get(x.Name)
		if !ok {
			return nil, errorf(x.Pos, "name %q is not defined", x.Name)
		}
		return v, nil
	case *FString:
		var b strings.Builder
		if err := in.render(ctx, env, x.Parts, &b); err != nil {
			return nil, wrapErr(x.Pos, err)
		}
		return b.String(), nil
	case *ListLit:
		var out []Value
		for _, e := range x.Elems {
			if sp, ok := e.(*Spread); ok {
				v, err := in.eval(ctx, env, sp.X)
				if err != nil {
					return nil, err
				}
				items, err := iterate(v)
				if err != nil {
					return nil, wrapErr(sp.Pos, err)
				}
				out = append(out, items...)
				continue
			}
			v, err := in.eval(ctx, env, e)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return NewList(out...), nil
	case *DictLit:
		d := NewDict()
		for _, e := range x.Entries {
			if e.Key == nil {
				v, err := in.eval(ctx, env, e.Value)
				if err != nil {
					return nil, err
				}
				src, ok := v.(*Dict)
				if !ok {
					return nil, errorf(x.Pos, "** expects a dict, got %s", typeName(v))
				}
				for _, k := range src.keys {
					d.set(k, src.m[k])
				}
				continue
			}
			k, err := in.eval(ctx, env, e.Key)
			if err != nil {
				return nil, err
			}
			ks, err := dictKey(k)
			if err != nil {
				return nil, wrapErr(e.Key.P(), err)
			}
			v, err := in.eval(ctx, env, e.Value)
			if err != nil {
				return nil, err
			}
			d.set(ks, v)
		}
		return d, nil
	case *Comprehension:
		return in.comprehension(ctx, env, x)
	case *Spawn:
		return in.spawn(ctx, env, x.X), nil
	case *Unary:
		v, err := in.eval(ctx, env, x.X)
		if err != nil {
			return nil, err
		}
		switch x.Op {
		case "not":
			return !truthy(v), nil
		case "-":
			switch n := v.(type) {
			case int64:
				return -n, nil
			case float64:
				return -n, nil
			}
		case "+":
			switch v.(type) {
			case int64, float64:
				return v, nil
			}
		}
		return nil, errorf(x.Pos, "bad operand type for unary %s: %s", x.Op, typeName(v))
	case *Binary:
		if x.Op == "and" || x.Op == "or" {
			l, err := in.eval(ctx, env, x.L)
			if err != nil {
				return nil, err
			}
			if (x.Op == "and") != truthy(l) {
				return l, nil
			}
			return in.eval(ctx, env, x.R)
		}
		l, err := in.eval(ctx, env, x.L)
		if err != nil {
			return nil, err
		}
		r, err := in.eval(ctx, env, x.R)
		if err != nil {
			return nil, err
		}
		v, err := binop(x.Op, l, r)
		if err != nil {
			return nil, wrapErr(x.Pos, err)
		}
		return v, nil
	case *Ternary:
		c, err := in.eval(ctx, env, x.Cond)
		if err != nil {
			return nil, err
		}
		if truthy(c) {
			return in.eval(ctx, env, x.Then)
		}
		return in.eval(ctx, env, x.Else)
	case *Lambda:
		return in.makeFunction(ctx, env, "<lambda>", x.Params, nil, x.Body, "")
	case *Call:
		fn, err := in.eval(ctx, env, x.Fn)
		if err != nil {
			return nil, err
		}
		args, kw, err := in.evalArgs(ctx, env, x.Args)
		if err != nil {
			return nil, err
		}
		return in.call(ctx, x.Pos, fn, args, kw)
	case *Pipe:
		l, err := in.eval(ctx, env, x.L)
		if err != nil {
			return nil, err
		}
		if c, ok := x.R.(*Call); ok {
			fn, err := in.eval(ctx, env, c.Fn)
			if err != nil {
				return nil, err
			}
			args, kw, err := in.evalArgs(ctx, env, c.Args)
			if err != nil {
				return nil, err
			}
			return in.call(ctx, x.Pos, fn, append([]Value{l}, args...), kw)
		}
		fn, err := in.eval(ctx, env, x.R)
		if err != nil {
			return nil, err
		}
		return in.call(ctx, x.Pos, fn, []Value{l}, nil)
	case *Attr:
		v, err := in.eval(ctx, env, x.X)
		if err != nil {
			return nil, err
		}
		a, err := getAttr(v, x.Name)
		if err != nil {
			return nil, wrapErr(x.Pos, err)
		}
		return a, nil
	case *Index:
		v, err := in.eval(ctx, env, x.X)
		if err != nil {
			return nil, err
		}
		i, err := in.eval(ctx, env, x.Index)
		if err != nil {
			return nil, err
		}
		r, err := index(v, i)
		if err != nil {
			return nil, wrapErr(x.Pos, err)
		}
		return r, nil
	case *Slice:
		v, err := in.eval(ctx, env, x.X)
		if err != nil {
			return nil, err
		}
		var bounds [3]Value
		for i, e := range []Expr{x.Lo, x.Hi, x.Step} {
			if e != nil {
				if bounds[i], err = in.eval(ctx, env, e); err != nil {
					return nil, err
				}
			}
		}
		r, err := slice(v, bounds[0], bounds[1], bounds[2])
		if err != nil {
			return nil, wrapErr(x.Pos, err)
		}
		return r, nil
	case *Spread:
		return nil, errorf(x.Pos, "* is only allowed in lists and calls")
	}
	return nil, errorf(x.P(), "cannot evaluate %T", x)
}

func (in *Interp) evalArgs(ctx context.Context, env *Env, args []Arg) ([]Value, *Dict, error) {
	var pos []Value
	var kw *Dict
	for _, a := range args {
		v, err := in.eval(ctx, env, a.Value)
		if err != nil {
			return nil, nil, err
		}
		switch {
		case a.Star:
			items, err := iterate(v)
			if err != nil {
				return nil, nil, wrapErr(a.Value.P(), err)
			}
			pos = append(pos, items...)
		case a.Name != "":
			if kw == nil {
				kw = NewDict()
			}
			kw.set(a.Name, v)
		default:
			pos = append(pos, v)
		}
	}
	return pos, kw, nil
}

func (in *Interp) call(ctx context.Context, pos Pos, fn Value, args []Value, kw *Dict) (Value, error) {
	c, ok := fn.(Callable)
	if !ok {
		return nil, errorf(pos, "%s is not callable", typeName(fn))
	}
	v, err := c.Call(ctx, args, kw)
	if err != nil {
		var le *Error
		if !errors.As(err, &le) && !errors.Is(err, context.Canceled) {
			return nil, wrapErr(pos, err)
		}
		return nil, err
	}
	return v, nil
}

func (in *Interp) comprehension(ctx context.Context, env *Env, c *Comprehension) (Value, error) {
	iv, err := in.eval(ctx, env, c.Iter)
	if err != nil {
		return nil, err
	}
	scope := NewEnv(env)
	var out []Value
	d := NewDict()
	err = forEach(ctx, iv, func(it Value) error {
		if err := in.bind(scope, c.Pos, c.Vars, it); err != nil {
			return err
		}
		for _, cond := range c.Conds {
			cv, err := in.eval(ctx, scope, cond)
			if err != nil {
				return err
			}
			if !truthy(cv) {
				return nil
			}
		}
		v, err := in.eval(ctx, scope, c.Elem)
		if err != nil {
			return err
		}
		if c.Kind == '{' {
			k, err := in.eval(ctx, scope, c.Key)
			if err != nil {
				return err
			}
			ks, err := dictKey(k)
			if err != nil {
				return wrapErr(c.Pos, err)
			}
			d.set(ks, v)
			return nil
		}
		out = append(out, v)
		return nil
	})
	if err != nil {
		var le *Error
		if !errors.As(err, &le) && !errors.Is(err, context.Canceled) {
			return nil, wrapErr(c.Pos, err)
		}
		return nil, err
	}
	if c.Kind == '{' {
		return d, nil
	}
	return NewList(out...), nil
}

func (in *Interp) render(ctx context.Context, env *Env, parts []TmplPart, b *strings.Builder) error {
	for _, p := range parts {
		switch p := p.(type) {
		case TmplText:
			b.WriteString(string(p))
		case TmplExpr:
			v, err := in.eval(ctx, env, p.X)
			if err != nil {
				return err
			}
			b.WriteString(Str(v))
		case TmplFor:
			iv, err := in.eval(ctx, env, p.Iter)
			if err != nil {
				return err
			}
			items, err := iterate(iv)
			if err != nil {
				return err
			}
			scope := NewEnv(env)
			for _, it := range items {
				if err := in.bind(scope, Pos{}, p.Vars, it); err != nil {
					return err
				}
				if err := in.render(ctx, scope, p.Body, b); err != nil {
					return err
				}
			}
		case TmplIf:
			done := false
			for i, c := range p.Conds {
				cv, err := in.eval(ctx, env, c)
				if err != nil {
					return err
				}
				if truthy(cv) {
					if err := in.render(ctx, env, p.Bodies[i], b); err != nil {
						return err
					}
					done = true
					break
				}
			}
			if !done && len(p.Bodies) > len(p.Conds) {
				if err := in.render(ctx, env, p.Bodies[len(p.Conds)], b); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// ---- functions ----

// Function is a user-defined function or lambda (a closure).
type Function struct {
	Name     string
	Params   []Param
	Defaults []Value
	Body     []Stmt
	Expr     Expr // lambda body
	Doc      string
	Env      *Env
	in       *Interp
}

func (f *Function) String() string { return fmt.Sprintf("<function %s>", f.Name) }

func (f *Function) Call(ctx context.Context, args []Value, kw *Dict) (Value, error) {
	scope := NewEnv(f.Env)
	if err := bindParams(f.Name, f.Params, f.Defaults, scope, args, kw); err != nil {
		return nil, err
	}
	if f.Expr != nil {
		return f.in.eval(ctx, scope, f.Expr)
	}
	// a function's value comes only from return; falling off the end is None
	_, err := f.in.execBlock(ctx, scope, f.Body)
	var ret *returnSignal
	if errors.As(err, &ret) {
		return ret.value, nil
	}
	return nil, err
}

func bindParams(name string, params []Param, defaults []Value, scope *Env, args []Value, kw *Dict) error {
	used := map[string]bool{}
	ai := 0
	for i, p := range params {
		if p.Star {
			scope.Set(p.Name, NewList(append([]Value(nil), args[min(ai, len(args)):]...)...))
			ai = len(args)
			continue
		}
		if ai < len(args) {
			scope.Set(p.Name, args[ai])
			ai++
			if kw != nil {
				if _, dup := kw.m[p.Name]; dup {
					return fmt.Errorf("%s() got multiple values for %q", name, p.Name)
				}
			}
			continue
		}
		if kw != nil {
			if v, ok := kw.m[p.Name]; ok {
				scope.Set(p.Name, v)
				used[p.Name] = true
				continue
			}
		}
		if p.Default != nil {
			scope.Set(p.Name, defaults[i])
			continue
		}
		return fmt.Errorf("%s() missing argument %q", name, p.Name)
	}
	if ai < len(args) {
		return fmt.Errorf("%s() takes %d positional arguments but %d were given", name, len(params), len(args))
	}
	if kw != nil {
		for _, k := range kw.keys {
			if !used[k] {
				return fmt.Errorf("%s() got an unexpected keyword argument %q", name, k)
			}
		}
	}
	return nil
}

// Builtin is a function implemented in Go.
type Builtin struct {
	Name string
	Fn   func(ctx context.Context, args []Value, kw *Dict) (Value, error)
}

func (b *Builtin) String() string { return fmt.Sprintf("<builtin %s>", b.Name) }

func (b *Builtin) Call(ctx context.Context, args []Value, kw *Dict) (Value, error) {
	return b.Fn(ctx, args, kw)
}

// ---- operators ----

func binop(op string, l, r Value) (Value, error) {
	switch op {
	case "==":
		return equal(l, r), nil
	case "!=":
		return !equal(l, r), nil
	case "is":
		return identical(l, r), nil
	case "is not":
		return !identical(l, r), nil
	case "<", "<=", ">", ">=":
		c, err := compare(l, r)
		if err != nil {
			return nil, err
		}
		switch op {
		case "<":
			return c < 0, nil
		case "<=":
			return c <= 0, nil
		case ">":
			return c > 0, nil
		}
		return c >= 0, nil
	case "in", "not in":
		ok, err := contains(r, l)
		if err != nil {
			return nil, err
		}
		return ok == (op == "in"), nil
	case "|":
		ld, ok1 := l.(*Dict)
		rd, ok2 := r.(*Dict)
		if !ok1 || !ok2 {
			break
		}
		d := ld.copy()
		for _, k := range rd.keys {
			d.set(k, rd.m[k])
		}
		return d, nil
	case "+":
		switch a := l.(type) {
		case string:
			if b, ok := r.(string); ok {
				return a + b, nil
			}
		case *List:
			if b, ok := r.(*List); ok {
				out := make([]Value, 0, len(a.Elems)+len(b.Elems))
				return NewList(append(append(out, a.Elems...), b.Elems...)...), nil
			}
		}
	case "*":
		if s, n, ok := seqTimes(l, r); ok {
			return repeat(s, n), nil
		}
		if s, n, ok := seqTimes(r, l); ok {
			return repeat(s, n), nil
		}
	}
	return arith(op, l, r)
}

func identical(l, r Value) bool {
	switch l.(type) {
	case nil, bool, int64, float64, string:
		return equal(l, r)
	}
	return l == r
}

func seqTimes(s, n Value) (Value, int64, bool) {
	k, ok := n.(int64)
	if !ok {
		return nil, 0, false
	}
	switch s.(type) {
	case string, *List:
		return s, k, true
	}
	return nil, 0, false
}

func repeat(s Value, n int64) Value {
	if n < 0 {
		n = 0
	}
	switch s := s.(type) {
	case string:
		return strings.Repeat(s, int(n))
	case *List:
		var out []Value
		for i := int64(0); i < n; i++ {
			out = append(out, s.Elems...)
		}
		return NewList(out...)
	}
	return nil
}

func arith(op string, l, r Value) (Value, error) {
	li, lInt := l.(int64)
	ri, rInt := r.(int64)
	if lInt && rInt {
		switch op {
		case "+":
			return li + ri, nil
		case "-":
			return li - ri, nil
		case "*":
			return li * ri, nil
		case "/":
			if ri == 0 {
				return nil, fmt.Errorf("division by zero")
			}
			return float64(li) / float64(ri), nil
		case "//":
			if ri == 0 {
				return nil, fmt.Errorf("division by zero")
			}
			q := li / ri
			if (li%ri != 0) && ((li < 0) != (ri < 0)) {
				q--
			}
			return q, nil
		case "%":
			if ri == 0 {
				return nil, fmt.Errorf("modulo by zero")
			}
			m := li % ri
			if m != 0 && (m < 0) != (ri < 0) {
				m += ri
			}
			return m, nil
		case "**":
			if ri >= 0 {
				res := int64(1)
				for i := int64(0); i < ri; i++ {
					res *= li
				}
				return res, nil
			}
			return math.Pow(float64(li), float64(ri)), nil
		}
	}
	lf, ok1 := toFloat(l)
	rf, ok2 := toFloat(r)
	if !ok1 || !ok2 {
		return nil, fmt.Errorf("unsupported operand types for %s: %s and %s", op, typeName(l), typeName(r))
	}
	switch op {
	case "+":
		return lf + rf, nil
	case "-":
		return lf - rf, nil
	case "*":
		return lf * rf, nil
	case "/":
		if rf == 0 {
			return nil, fmt.Errorf("division by zero")
		}
		return lf / rf, nil
	case "//":
		if rf == 0 {
			return nil, fmt.Errorf("division by zero")
		}
		return math.Floor(lf / rf), nil
	case "%":
		if rf == 0 {
			return nil, fmt.Errorf("modulo by zero")
		}
		m := math.Mod(lf, rf)
		if m != 0 && (m < 0) != (rf < 0) {
			m += rf
		}
		return m, nil
	case "**":
		return math.Pow(lf, rf), nil
	}
	return nil, fmt.Errorf("unknown operator %s", op)
}

func toFloat(v Value) (float64, bool) {
	switch n := v.(type) {
	case int64:
		return float64(n), true
	case float64:
		return n, true
	case bool:
		return float64(b2i(n)), true
	}
	return 0, false
}

func contains(container, item Value) (bool, error) {
	switch c := container.(type) {
	case string:
		s, ok := item.(string)
		if !ok {
			return false, fmt.Errorf("'in <str>' requires a str, got %s", typeName(item))
		}
		return strings.Contains(c, s), nil
	case *List:
		for _, e := range c.Elems {
			if equal(e, item) {
				return true, nil
			}
		}
		return false, nil
	case *Dict:
		k, ok := item.(string)
		if !ok {
			return false, nil
		}
		_, has := c.m[k]
		return has, nil
	}
	return false, fmt.Errorf("argument of type %s is not iterable", typeName(container))
}

func dictKey(k Value) (string, error) {
	switch k := k.(type) {
	case string:
		return k, nil
	case int64, float64, bool:
		return Str(k), nil
	}
	return "", fmt.Errorf("dict keys must be strings, got %s", typeName(k))
}

func iterate(v Value) ([]Value, error) {
	switch v := v.(type) {
	case *List:
		return v.Elems, nil
	case string:
		out := make([]Value, 0, len(v))
		for _, r := range v {
			out = append(out, string(r))
		}
		return out, nil
	case *Dict:
		out := make([]Value, len(v.keys))
		for i, k := range v.keys {
			out[i] = k
		}
		return out, nil
	case *Stream:
		return v.drain(context.Background())
	}
	return nil, fmt.Errorf("%s is not iterable", typeName(v))
}

func index(v, i Value) (Value, error) {
	switch c := v.(type) {
	case *List:
		n, ok := i.(int64)
		if !ok {
			return nil, fmt.Errorf("list indices must be integers, not %s", typeName(i))
		}
		if n < 0 {
			n += int64(len(c.Elems))
		}
		if n < 0 || n >= int64(len(c.Elems)) {
			return nil, fmt.Errorf("list index out of range")
		}
		return c.Elems[n], nil
	case string:
		n, ok := i.(int64)
		if !ok {
			return nil, fmt.Errorf("string indices must be integers, not %s", typeName(i))
		}
		rs := []rune(c)
		if n < 0 {
			n += int64(len(rs))
		}
		if n < 0 || n >= int64(len(rs)) {
			return nil, fmt.Errorf("string index out of range")
		}
		return string(rs[n]), nil
	case *Dict:
		k, err := dictKey(i)
		if err != nil {
			return nil, err
		}
		val, ok := c.m[k]
		if !ok {
			return nil, fmt.Errorf("key %s not found", quote(k))
		}
		return val, nil
	case Attrs:
		if k, ok := i.(string); ok {
			if a, ok := c.Attr(k); ok {
				return a, nil
			}
			return nil, fmt.Errorf("%s has no item %s", typeName(v), quote(k))
		}
	}
	return nil, fmt.Errorf("%s is not subscriptable", typeName(v))
}

func slice(v, lo, hi, step Value) (Value, error) {
	var n int
	switch c := v.(type) {
	case *List:
		n = len(c.Elems)
	case string:
		n = len([]rune(c))
	default:
		return nil, fmt.Errorf("%s cannot be sliced", typeName(v))
	}
	st := int64(1)
	if step != nil {
		s, ok := step.(int64)
		if !ok || s == 0 {
			return nil, fmt.Errorf("slice step must be a non-zero integer")
		}
		st = s
	}
	bound := func(b Value, def int64) (int64, error) {
		if b == nil {
			return def, nil
		}
		x, ok := b.(int64)
		if !ok {
			return 0, fmt.Errorf("slice indices must be integers")
		}
		if x < 0 {
			x += int64(n)
		}
		if st > 0 {
			return max(0, min(x, int64(n))), nil
		}
		return max(-1, min(x, int64(n)-1)), nil
	}
	var start, stop int64
	var err error
	if st > 0 {
		if start, err = bound(lo, 0); err != nil {
			return nil, err
		}
		if stop, err = bound(hi, int64(n)); err != nil {
			return nil, err
		}
	} else {
		if start, err = bound(lo, int64(n)-1); err != nil {
			return nil, err
		}
		if stop, err = bound(hi, -1); err != nil {
			return nil, err
		}
	}
	var idx []int64
	for i := start; (st > 0 && i < stop) || (st < 0 && i > stop); i += st {
		idx = append(idx, i)
	}
	switch c := v.(type) {
	case *List:
		out := make([]Value, len(idx))
		for j, i := range idx {
			out[j] = c.Elems[i]
		}
		return NewList(out...), nil
	case string:
		rs := []rune(c)
		out := make([]rune, len(idx))
		for j, i := range idx {
			out[j] = rs[i]
		}
		return string(out), nil
	}
	return nil, nil
}
