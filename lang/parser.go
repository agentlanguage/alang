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
	"strconv"
	"strings"
)

type parser struct {
	toks []Token
	i    int
}

// Parse parses a full program.
func Parse(src string) ([]Stmt, error) {
	toks, err := Lex(src)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks}
	return p.program()
}

// ParseExpr parses a single expression (used for f-string interpolations).
func ParseExpr(src string) (Expr, error) {
	toks, err := Lex(src)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks}
	var x Expr
	err = catch(func() {
		x = p.expr()
		p.skipNewlines()
		if p.peek().Kind != EOF {
			p.fail("unexpected %s in expression", p.peek())
		}
	})
	return x, err
}

type parseErr struct{ err *Error }

func catch(f func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			if pe, ok := r.(parseErr); ok {
				err = pe.err
				return
			}
			panic(r)
		}
	}()
	f()
	return nil
}

func (p *parser) program() ([]Stmt, error) {
	var stmts []Stmt
	err := catch(func() {
		p.skipNewlines()
		for p.peek().Kind != EOF {
			stmts = append(stmts, p.stmt())
			p.skipNewlines()
		}
	})
	return stmts, err
}

func (p *parser) peek() Token { return p.toks[p.i] }
func (p *parser) peekN(n int) Token {
	if p.i+n < len(p.toks) {
		return p.toks[p.i+n]
	}
	return p.toks[len(p.toks)-1]
}
func (p *parser) next() Token {
	t := p.toks[p.i]
	if p.i < len(p.toks)-1 {
		p.i++
	}
	return t
}

func (p *parser) fail(format string, args ...any) {
	panic(parseErr{errorf(p.peek().Pos, format, args...)})
}

func (p *parser) isOp(s string) bool {
	t := p.peek()
	return t.Kind == OP && t.Text == s
}

func (p *parser) isKw(s string) bool {
	t := p.peek()
	return t.Kind == NAME && t.Text == s
}

func (p *parser) acceptOp(s string) bool {
	if p.isOp(s) {
		p.next()
		return true
	}
	return false
}

func (p *parser) acceptKw(s string) bool {
	if p.isKw(s) {
		p.next()
		return true
	}
	return false
}

func (p *parser) expectOp(s string) Token {
	if !p.isOp(s) {
		p.fail("expected %q, found %s", s, p.peek())
	}
	return p.next()
}

func (p *parser) expectKw(s string) Token {
	if !p.isKw(s) {
		p.fail("expected %q, found %s", s, p.peek())
	}
	return p.next()
}

func (p *parser) expectName() Token {
	t := p.peek()
	if t.Kind != NAME || keywords[t.Text] {
		p.fail("expected name, found %s", t)
	}
	return p.next()
}

func (p *parser) skipNewlines() {
	for p.peek().Kind == NEWLINE {
		p.next()
	}
}

var keywords = map[string]bool{
	"def": true, "lambda": true, "if": true, "elif": true, "else": true,
	"for": true, "in": true, "return": true, "and": true, "or": true,
	"not": true, "True": true, "False": true, "None": true, "pass": true, "is": true,
	"spawn": true, "try": true, "except": true,
}

// ---- statements ----

func (p *parser) stmt() Stmt {
	t := p.peek()
	switch {
	case p.isOp("@"):
		var decos []Expr
		for p.acceptOp("@") {
			decos = append(decos, p.expr())
			p.expectNewline()
		}
		if !p.isKw("def") {
			p.fail("decorator must be followed by def")
		}
		d := p.def()
		d.Decorators = decos
		return d
	case p.isKw("def"):
		return p.def()
	case p.isKw("if"):
		return p.ifStmt()
	case p.isKw("for"):
		return p.forStmt()
	case p.isKw("try") && !(p.peekN(1).Kind == OP && p.peekN(1).Text == "("):
		return p.tryStmt()
	case t.Kind == NAME && (t.Text == "agent" || t.Text == "swarm" || t.Text == "mcp") &&
		p.peekN(1).Kind == NAME && p.peekN(2).Kind == OP && p.peekN(2).Text == ":":
		p.fail("`%s %s:` is gone; write `%s = %s(...)` with keyword arguments", t.Text, p.peekN(1).Text, p.peekN(1).Text, t.Text)
	}
	s := p.simpleStmt()
	p.expectNewline()
	return s
}

func (p *parser) expectNewline() {
	switch p.peek().Kind {
	case NEWLINE:
		p.next()
	case EOF, DEDENT:
	default:
		p.fail("unexpected %s", p.peek())
	}
}

func (p *parser) simpleStmt() Stmt {
	t := p.peek()
	switch {
	case p.acceptKw("return"):
		if k := p.peek().Kind; k == NEWLINE || k == EOF || k == DEDENT {
			return &Return{Pos: t.Pos}
		}
		return &Return{Pos: t.Pos, Value: p.exprList()}
	case p.acceptKw("pass"):
		return &Pass{Pos: t.Pos}
	}
	// assignment: NAME (, NAME)* = expr
	if t.Kind == NAME && !keywords[t.Text] {
		j := p.i
		var names []string
		for {
			tk := p.toks[j]
			if tk.Kind != NAME || keywords[tk.Text] {
				names = nil
				break
			}
			names = append(names, tk.Text)
			j++
			if p.toks[j].Kind == OP && p.toks[j].Text == "," {
				j++
				continue
			}
			if !(p.toks[j].Kind == OP && p.toks[j].Text == "=") {
				names = nil
			}
			break
		}
		if names != nil {
			p.i = j + 1
			return &Assign{Pos: t.Pos, Targets: names, Value: p.exprList()}
		}
	}
	x := p.exprList()
	if p.isOp("=") {
		p.fail("can only assign to names (values are immutable)")
	}
	return &ExprStmt{Pos: t.Pos, X: x}
}

// exprList parses `a, b, c` (Python's bare tuple) as a list.
func (p *parser) exprList() Expr {
	x := p.expr()
	if !p.isOp(",") {
		return x
	}
	l := &ListLit{Pos: x.P(), Elems: []Expr{x}}
	for p.acceptOp(",") {
		if k := p.peek().Kind; k == NEWLINE || k == EOF || k == DEDENT {
			break
		}
		l.Elems = append(l.Elems, p.expr())
	}
	return l
}

func (p *parser) block() []Stmt {
	p.expectOp(":")
	if p.peek().Kind != NEWLINE {
		s := p.simpleStmt()
		p.expectNewline()
		return []Stmt{s}
	}
	p.next()
	if p.peek().Kind != INDENT {
		p.fail("expected an indented block")
	}
	p.next()
	var stmts []Stmt
	for p.peek().Kind != DEDENT && p.peek().Kind != EOF {
		stmts = append(stmts, p.stmt())
		p.skipNewlines()
	}
	if p.peek().Kind == DEDENT {
		p.next()
	}
	return stmts
}

func (p *parser) def() *Def {
	t := p.expectKw("def")
	name := p.expectName().Text
	p.expectOp("(")
	params := p.params(")", true)
	p.expectOp(")")
	if p.acceptOp("->") {
		p.typeAnnot()
	}
	body := p.block()
	d := &Def{Pos: t.Pos, Name: name, Params: params, Body: body}
	d.Doc, d.Body = docstring(body)
	if pos, ok := discardedValue(d.Body); ok {
		panic(parseErr{errorf(pos, "function %s ends with a value that is thrown away; use return", name)})
	}
	return d
}

// discardedValue finds an expression statement at the end of a function
// body (or at the end of a branch of a final if or try) whose value would
// be thrown away, such as `x + 1`. Functions return only through return.
// Calls, pipes and spawns are allowed, since they may be run for their
// effects.
func discardedValue(body []Stmt) (Pos, bool) {
	if len(body) == 0 {
		return Pos{}, false
	}
	switch s := body[len(body)-1].(type) {
	case *ExprStmt:
		switch s.X.(type) {
		case *Call, *Pipe, *Spawn:
			return Pos{}, false
		}
		return s.Pos, true
	case *IfStmt:
		for _, b := range s.Blocks {
			if pos, ok := discardedValue(b); ok {
				return pos, true
			}
		}
	case *TryStmt:
		if pos, ok := discardedValue(s.Body); ok {
			return pos, true
		}
		return discardedValue(s.Handler)
	}
	return Pos{}, false
}

func docstring(body []Stmt) (string, []Stmt) {
	if len(body) > 0 {
		if es, ok := body[0].(*ExprStmt); ok {
			if lit, ok := es.X.(*Lit); ok {
				if s, ok := lit.Value.(string); ok {
					return s, body[1:]
				}
			}
		}
	}
	return "", body
}

func (p *parser) params(end string, annotations bool) []Param {
	var params []Param
	for !p.isOp(end) {
		var prm Param
		if p.acceptOp("*") {
			prm.Star = true
		}
		prm.Name = p.expectName().Text
		if annotations && p.acceptOp(":") {
			prm.Type = p.typeAnnot()
		}
		if p.acceptOp("=") {
			prm.Default = p.ternary()
		}
		params = append(params, prm)
		if !p.acceptOp(",") {
			break
		}
	}
	return params
}

// typeAnnot parses an annotation like `str`, `list[str]` or `int | None`
// and returns the base type name.
func (p *parser) typeAnnot() string {
	t := p.peek()
	if t.Kind == STRING {
		p.next()
		return t.Text
	}
	name := p.expectName().Text
	if p.acceptOp("[") {
		depth := 1
		for depth > 0 && p.peek().Kind != EOF {
			if p.isOp("[") {
				depth++
			} else if p.isOp("]") {
				depth--
			}
			p.next()
		}
	}
	if p.acceptOp("|") {
		if !p.acceptKw("None") {
			p.typeAnnot()
		}
	}
	return name
}

func (p *parser) ifStmt() Stmt {
	t := p.expectKw("if")
	s := &IfStmt{Pos: t.Pos}
	s.Conds = append(s.Conds, p.expr())
	s.Blocks = append(s.Blocks, p.block())
	for {
		p.skipNewlinesBefore("elif", "else")
		if p.acceptKw("elif") {
			s.Conds = append(s.Conds, p.expr())
			s.Blocks = append(s.Blocks, p.block())
			continue
		}
		if p.acceptKw("else") {
			s.Blocks = append(s.Blocks, p.block())
		}
		return s
	}
}

// skipNewlinesBefore lets elif/else follow blank lines.
func (p *parser) skipNewlinesBefore(kws ...string) {
	j := p.i
	for p.toks[j].Kind == NEWLINE {
		j++
	}
	for _, kw := range kws {
		if p.toks[j].Kind == NAME && p.toks[j].Text == kw {
			p.i = j
			return
		}
	}
}

func (p *parser) forStmt() Stmt {
	t := p.expectKw("for")
	vars := p.forVars()
	p.expectKw("in")
	iter := p.expr()
	return &ForStmt{Pos: t.Pos, Vars: vars, Iter: iter, Body: p.block()}
}

// tryStmt parses `try: block except [name]: block`.
func (p *parser) tryStmt() Stmt {
	t := p.expectKw("try")
	s := &TryStmt{Pos: t.Pos, Body: p.block()}
	p.skipNewlinesBefore("except")
	if !p.acceptKw("except") {
		p.fail("expected except after the try block")
	}
	if !p.isOp(":") {
		s.Name = p.expectName().Text
	}
	s.Handler = p.block()
	return s
}

func (p *parser) forVars() []string {
	vars := []string{p.expectName().Text}
	for p.acceptOp(",") {
		vars = append(vars, p.expectName().Text)
	}
	return vars
}

// ---- expressions ----

func (p *parser) expr() Expr {
	l := p.ternary()
	for p.isOp("|>") {
		t := p.next()
		r := p.ternary()
		l = &Pipe{Pos: t.Pos, L: l, R: r}
	}
	return l
}

func (p *parser) ternary() Expr {
	if p.isKw("lambda") {
		return p.lambda()
	}
	x := p.or()
	if p.isKw("if") {
		t := p.next()
		cond := p.or()
		p.expectKw("else")
		return &Ternary{Pos: t.Pos, Cond: cond, Then: x, Else: p.ternary()}
	}
	return x
}

func (p *parser) lambda() Expr {
	t := p.expectKw("lambda")
	params := p.params(":", false)
	p.expectOp(":")
	return &Lambda{Pos: t.Pos, Params: params, Body: p.ternary()}
}

func (p *parser) or() Expr {
	x := p.and()
	for p.isKw("or") {
		t := p.next()
		x = &Binary{Pos: t.Pos, Op: "or", L: x, R: p.and()}
	}
	return x
}

func (p *parser) and() Expr {
	x := p.not()
	for p.isKw("and") {
		t := p.next()
		x = &Binary{Pos: t.Pos, Op: "and", L: x, R: p.not()}
	}
	return x
}

func (p *parser) not() Expr {
	if p.isKw("not") {
		t := p.next()
		return &Unary{Pos: t.Pos, Op: "not", X: p.not()}
	}
	return p.comparison()
}

func (p *parser) compOp() (string, bool) {
	t := p.peek()
	if t.Kind == OP {
		switch t.Text {
		case "==", "!=", "<", "<=", ">", ">=":
			p.next()
			return t.Text, true
		}
	}
	if t.Kind == NAME {
		switch t.Text {
		case "in":
			p.next()
			return "in", true
		case "not":
			if n := p.peekN(1); n.Kind == NAME && n.Text == "in" {
				p.next()
				p.next()
				return "not in", true
			}
		case "is":
			p.next()
			if p.acceptKw("not") {
				return "is not", true
			}
			return "is", true
		}
	}
	return "", false
}

func (p *parser) comparison() Expr {
	x := p.bitor()
	var result Expr
	for {
		pos := p.peek().Pos
		op, ok := p.compOp()
		if !ok {
			break
		}
		r := p.bitor()
		cmp := &Binary{Pos: pos, Op: op, L: x, R: r}
		if result == nil {
			result = cmp
		} else {
			result = &Binary{Pos: pos, Op: "and", L: result, R: cmp}
		}
		x = r
	}
	if result == nil {
		return x
	}
	return result
}

func (p *parser) bitor() Expr {
	x := p.additive()
	for p.isOp("|") {
		t := p.next()
		x = &Binary{Pos: t.Pos, Op: "|", L: x, R: p.additive()}
	}
	return x
}

func (p *parser) additive() Expr {
	x := p.multiplicative()
	for p.isOp("+") || p.isOp("-") {
		t := p.next()
		x = &Binary{Pos: t.Pos, Op: t.Text, L: x, R: p.multiplicative()}
	}
	return x
}

func (p *parser) multiplicative() Expr {
	x := p.unary()
	for p.isOp("*") || p.isOp("/") || p.isOp("//") || p.isOp("%") {
		t := p.next()
		x = &Binary{Pos: t.Pos, Op: t.Text, L: x, R: p.unary()}
	}
	return x
}

func (p *parser) unary() Expr {
	t := p.peek()
	switch {
	case p.isOp("-") || p.isOp("+"):
		p.next()
		return &Unary{Pos: t.Pos, Op: t.Text, X: p.unary()}
	case p.acceptKw("spawn"):
		// like lambda, spawn takes everything to its right:
		// `spawn fetch(u) |> summarize` runs the whole pipeline
		return &Spawn{Pos: t.Pos, X: p.expr()}
	case t.Kind == NAME && t.Text == "await" && p.startsOperand(p.toks[p.i+1]):
		// `await x` is sugar for await(x); `await(x, timeout=1)` is a call
		p.next()
		return &Call{Pos: t.Pos, Fn: &Ident{Pos: t.Pos, Name: "await"}, Args: []Arg{{Value: p.unary()}}}
	}
	return p.power()
}

// startsOperand reports whether t can begin the operand of prefix `await`.
func (p *parser) startsOperand(t Token) bool {
	switch t.Kind {
	case INT, FLOAT, STRING, FSTRING:
		return true
	case NAME:
		return !keywords[t.Text] || t.Text == "spawn" || t.Text == "True" || t.Text == "False" || t.Text == "None"
	case OP:
		return t.Text == "[" || t.Text == "{"
	}
	return false
}

func (p *parser) power() Expr {
	x := p.postfix()
	if p.isOp("**") {
		t := p.next()
		return &Binary{Pos: t.Pos, Op: "**", L: x, R: p.unary()}
	}
	return x
}

func (p *parser) postfix() Expr {
	x := p.atom()
	for {
		t := p.peek()
		switch {
		case p.acceptOp("("):
			x = &Call{Pos: t.Pos, Fn: x, Args: p.args()}
			p.expectOp(")")
		case p.acceptOp("["):
			x = p.indexOrSlice(t.Pos, x)
			p.expectOp("]")
		case p.acceptOp("."):
			name := p.peek()
			if name.Kind != NAME {
				p.fail("expected attribute name")
			}
			p.next()
			x = &Attr{Pos: t.Pos, X: x, Name: name.Text}
		default:
			return x
		}
	}
}

func (p *parser) indexOrSlice(pos Pos, x Expr) Expr {
	var parts [3]Expr
	n := 0
	for {
		if !p.isOp(":") && !p.isOp("]") {
			parts[n] = p.expr()
		}
		if n < 2 && p.acceptOp(":") {
			n++
			continue
		}
		break
	}
	if n == 0 {
		if parts[0] == nil {
			p.fail("empty index")
		}
		return &Index{Pos: pos, X: x, Index: parts[0]}
	}
	return &Slice{Pos: pos, X: x, Lo: parts[0], Hi: parts[1], Step: parts[2]}
}

func (p *parser) args() []Arg {
	var args []Arg
	for !p.isOp(")") {
		switch {
		case p.acceptOp("*"):
			args = append(args, Arg{Star: true, Value: p.expr()})
		case p.peek().Kind == NAME && p.peekN(1).Kind == OP && p.peekN(1).Text == "=":
			name := p.next().Text
			p.next()
			args = append(args, Arg{Name: name, Value: p.expr()})
		default:
			pos := p.peek().Pos
			x := p.expr()
			if p.isKw("for") {
				// generator argument: f(x for x in xs)
				x = p.comprehension(pos, '[', nil, x)
			}
			args = append(args, Arg{Value: x})
		}
		if !p.acceptOp(",") {
			break
		}
	}
	return args
}

func (p *parser) comprehension(pos Pos, kind byte, key, elem Expr) Expr {
	c := &Comprehension{Pos: pos, Kind: kind, Key: key, Elem: elem}
	p.expectKw("for")
	c.Vars = p.forVars()
	p.expectKw("in")
	c.Iter = p.or()
	for p.acceptKw("if") {
		c.Conds = append(c.Conds, p.or())
	}
	if p.isKw("for") {
		p.fail("nested comprehension loops are not supported; compose with flatten() instead")
	}
	return c
}

func (p *parser) atom() Expr {
	t := p.peek()
	switch t.Kind {
	case INT:
		p.next()
		n, err := strconv.ParseInt(t.Text, 10, 64)
		if err != nil {
			p.fail("bad integer %s", t.Text)
		}
		return &Lit{Pos: t.Pos, Value: n}
	case FLOAT:
		p.next()
		f, err := strconv.ParseFloat(t.Text, 64)
		if err != nil {
			p.fail("bad number %s", t.Text)
		}
		return &Lit{Pos: t.Pos, Value: f}
	case STRING, FSTRING:
		return p.strings()
	case NAME:
		switch t.Text {
		case "True":
			p.next()
			return &Lit{Pos: t.Pos, Value: true}
		case "False":
			p.next()
			return &Lit{Pos: t.Pos, Value: false}
		case "None":
			p.next()
			return &Lit{Pos: t.Pos, Value: nil}
		case "lambda":
			return p.lambda()
		}
		if t.Text == "try" && p.peekN(1).Kind == OP && p.peekN(1).Text == "(" {
			p.fail("try() is gone; use a try/except block instead")
		}
		if keywords[t.Text] {
			p.fail("unexpected keyword %q", t.Text)
		}
		p.next()
		return &Ident{Pos: t.Pos, Name: t.Text}
	case OP:
		switch t.Text {
		case "(":
			p.next()
			x := p.expr()
			p.expectOp(")")
			return x
		case "[":
			return p.listLit()
		case "{":
			return p.dictLit()
		}
	case NEWLINE, EOF, INDENT, DEDENT:
		p.fail("unexpected end of expression")
	}
	p.fail("unexpected %s", t)
	return nil
}

// strings concatenates adjacent string literals; any f-string makes the
// result a template.
func (p *parser) strings() Expr {
	pos := p.peek().Pos
	var parts []TmplPart
	isF := false
	for p.peek().Kind == STRING || p.peek().Kind == FSTRING {
		t := p.next()
		if t.Kind == STRING {
			parts = append(parts, TmplText(t.Text))
			continue
		}
		isF = true
		tp, err := parseTemplate(t.Text)
		if err != nil {
			panic(parseErr{errorf(t.Pos, "in f-string: %v", err)})
		}
		parts = append(parts, tp...)
	}
	if !isF {
		var b strings.Builder
		for _, part := range parts {
			b.WriteString(string(part.(TmplText)))
		}
		return &Lit{Pos: pos, Value: b.String()}
	}
	return &FString{Pos: pos, Parts: parts}
}

func (p *parser) listLit() Expr {
	t := p.expectOp("[")
	l := &ListLit{Pos: t.Pos}
	for !p.isOp("]") {
		var x Expr
		if p.isOp("*") {
			st := p.next()
			x = &Spread{Pos: st.Pos, X: p.expr()}
		} else {
			x = p.expr()
		}
		if len(l.Elems) == 0 && p.isKw("for") {
			c := p.comprehension(t.Pos, '[', nil, x)
			p.expectOp("]")
			return c
		}
		l.Elems = append(l.Elems, x)
		if !p.acceptOp(",") {
			break
		}
	}
	p.expectOp("]")
	return l
}

func (p *parser) dictLit() Expr {
	t := p.expectOp("{")
	d := &DictLit{Pos: t.Pos}
	for !p.isOp("}") {
		if p.acceptOp("**") {
			d.Entries = append(d.Entries, DictEntry{Value: p.expr()})
		} else {
			k := p.expr()
			p.expectOp(":")
			v := p.expr()
			if len(d.Entries) == 0 && p.isKw("for") {
				c := p.comprehension(t.Pos, '{', k, v)
				p.expectOp("}")
				return c
			}
			d.Entries = append(d.Entries, DictEntry{Key: k, Value: v})
		}
		if !p.acceptOp(",") {
			break
		}
	}
	p.expectOp("}")
	return d
}
