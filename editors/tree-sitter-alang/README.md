# tree-sitter-alang

Tree-sitter grammar, queries, and self-hosted pure-Go [`gotreesitter`](https://github.com/odvcencio/gotreesitter) bindings for [alang](https://github.com/agentlanguage/alang).

## Features

- Full `alang` syntax matching `SPEC.md` and `lang/`:
  - 4-column tab indentation, `INDENT`/`DEDENT` blocks, backslash line continuations, bracketed multiline expressions, and blank lines before `elif`/`else`/`except`
  - Single-line blocks (`if x: y`, `def f(x): return x`)
  - Full operator precedence (`|>`, `lambda`, ternary `x if c else y`, `or`, `and`, `not`, chained comparisons including `not in`/`is not`, `|`, arithmetic, unary `+/-`, `spawn expr`, soft-keyword `await` vs `await(...)` calls, `**`)
  - Functions, decorators, parameter/return type annotations, list/dict spreads (`*xs`, `**d`), slices, list/dict comprehensions, and generator call arguments
  - Plain, raw (`r"..."`), triple-quoted, adjacent-concatenated, and f-string template literals (`{expr}`, `{expr!r}`, `{for ...}...{end}`, `{if ...}...{elif ...}...{else}...{end}`, `{{`/`}}`, and nested quotes)
- Editor queries under `queries/`:
  - `highlights.scm`
  - `locals.scm`
  - `tags.scm`
  - `folds.scm`
  - `indents.scm`

## Tree-sitter CLI & Editor Usage

Generate parser tables and run the corpus tests:

```sh
cd editors/tree-sitter-alang
tree-sitter generate
tree-sitter test
```

Parse `.al` files directly:

```sh
tree-sitter parse ../../examples/tour/main.al
```

## Pure-Go `gotreesitter` Usage

The `gotreesitter/` sub-module embeds a precompiled `grammar_blobs/alang.bin` and a hand-ported pure-Go external scanner (`alang_scanner.go`) with zero CGo dependencies. It registers `.al` and the `alang`/`al` aliases with `gotreesitter/grammars` on import.

```go
package main

import (
	"fmt"
	"log"

	alang "github.com/agentlanguage/alang/editors/tree-sitter-alang/gotreesitter"
	"github.com/odvcencio/gotreesitter"
)

func main() {
	lang, err := alang.Language()
	if err != nil {
		log.Fatal(err)
	}

	parser := gotreesitter.NewParser(lang)
	src := []byte("def greet(name: str) -> str:\n    f\"Hello {name}!\"\n")
	tree, err := parser.Parse(src)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Println(tree.RootNode().SExpr(lang))
}
```

Or via `gotreesitter/grammars` side-effect registration:

```go
import (
	_ "github.com/agentlanguage/alang/editors/tree-sitter-alang/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

entry := grammars.DetectLanguage("main.al")
lang := entry.Language()
```

### Regenerating the Precompiled Blob

After modifying `grammar.js` or `queries/*.scm`:

```sh
cd editors/tree-sitter-alang
tree-sitter generate
cd gotreesitter
go run ./internal/gen
go test -v ./...
```
