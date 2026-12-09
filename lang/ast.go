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

// Node is any AST node.
type Node interface{ P() Pos }

type (
	Expr interface{ Node }
	Stmt interface{ Node }
)

// Expressions.
type (
	Ident struct {
		Pos  Pos
		Name string
	}
	Lit struct {
		Pos   Pos
		Value Value
	}
	FString struct {
		Pos   Pos
		Parts []TmplPart
	}
	ListLit struct {
		Pos   Pos
		Elems []Expr // may contain *Spread
	}
	DictLit struct {
		Pos     Pos
		Entries []DictEntry
	}
	Comprehension struct {
		Pos   Pos
		Kind  byte // '[' list, '{' dict
		Key   Expr // dict only
		Elem  Expr
		Vars  []string
		Iter  Expr
		Conds []Expr
	}
	Spread struct {
		Pos Pos
		X   Expr
	}
	Unary struct {
		Pos Pos
		Op  string
		X   Expr
	}
	Binary struct {
		Pos  Pos
		Op   string
		L, R Expr
	}
	Ternary struct {
		Pos              Pos
		Cond, Then, Else Expr
	}
	Lambda struct {
		Pos    Pos
		Params []Param
		Body   Expr
	}
	Call struct {
		Pos  Pos
		Fn   Expr
		Args []Arg
	}
	Attr struct {
		Pos  Pos
		X    Expr
		Name string
	}
	Index struct {
		Pos   Pos
		X     Expr
		Index Expr
	}
	Slice struct {
		Pos          Pos
		X            Expr
		Lo, Hi, Step Expr // nil when omitted
	}
	Pipe struct {
		Pos  Pos
		L, R Expr
	}
	// Spawn is `spawn X`: X runs concurrently and the value is a future.
	Spawn struct {
		Pos Pos
		X   Expr
	}
)

type DictEntry struct {
	Key, Value Expr // Key == nil means Value is a **spread
}

type Arg struct {
	Name  string // keyword argument name, "" for positional
	Value Expr
	Star  bool // *args spread
}

type Param struct {
	Name    string
	Type    string // annotation, e.g. "str"; "" when absent
	Doc     string // string-literal annotation, e.g. `query: "search terms"`
	Default Expr
	Star    bool // *rest
}

// Template parts inside f-strings.
type (
	TmplPart interface{}
	TmplText string
	TmplExpr struct{ X Expr }
	TmplFor  struct {
		Vars []string
		Iter Expr
		Body []TmplPart
	}
	TmplIf struct {
		Conds  []Expr
		Bodies [][]TmplPart // len(Bodies) == len(Conds) or +1 for else
	}
)

// Statements.
type (
	ExprStmt struct {
		Pos Pos
		X   Expr
	}
	Assign struct {
		Pos     Pos
		Targets []string // a, b = ... destructures
		Value   Expr
	}
	Return struct {
		Pos   Pos
		Value Expr
	}
	Pass   struct{ Pos Pos }
	IfStmt struct {
		Pos    Pos
		Conds  []Expr
		Blocks [][]Stmt // len(Blocks) == len(Conds) or +1 for else
	}
	ForStmt struct {
		Pos  Pos
		Vars []string
		Iter Expr
		Body []Stmt
	}
	TryStmt struct {
		Pos     Pos
		Body    []Stmt
		Name    string // `except name:` binds the error message; "" for a bare except
		Handler []Stmt
	}
	Def struct {
		Pos        Pos
		Name       string
		Params     []Param
		Body       []Stmt
		Doc        string
		Decorators []Expr
	}
)

func (n *Ident) P() Pos         { return n.Pos }
func (n *Lit) P() Pos           { return n.Pos }
func (n *FString) P() Pos       { return n.Pos }
func (n *ListLit) P() Pos       { return n.Pos }
func (n *DictLit) P() Pos       { return n.Pos }
func (n *Comprehension) P() Pos { return n.Pos }
func (n *Spread) P() Pos        { return n.Pos }
func (n *Unary) P() Pos         { return n.Pos }
func (n *Binary) P() Pos        { return n.Pos }
func (n *Ternary) P() Pos       { return n.Pos }
func (n *Lambda) P() Pos        { return n.Pos }
func (n *Call) P() Pos          { return n.Pos }
func (n *Attr) P() Pos          { return n.Pos }
func (n *Index) P() Pos         { return n.Pos }
func (n *Slice) P() Pos         { return n.Pos }
func (n *Pipe) P() Pos          { return n.Pos }
func (n *Spawn) P() Pos         { return n.Pos }
func (n *ExprStmt) P() Pos      { return n.Pos }
func (n *Assign) P() Pos        { return n.Pos }
func (n *Return) P() Pos        { return n.Pos }
func (n *Pass) P() Pos          { return n.Pos }
func (n *IfStmt) P() Pos        { return n.Pos }
func (n *ForStmt) P() Pos       { return n.Pos }
func (n *TryStmt) P() Pos       { return n.Pos }
func (n *Def) P() Pos           { return n.Pos }
