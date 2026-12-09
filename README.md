# alang

A small language for agentic applications. It looks like a mini Python but
behaves functionally: values are immutable, every block is an expression, and
data flows through pipes. Agents, swarms, tools, MCP servers and prompt
templates are part of the language.

> **Note:** alang is built for educational purposes, to explore how a
> language for agents could look. It is not intended for production use.

```python
@tool
def word_count(text: str) -> int:
    "Counts the words in a text."
    len(text.split())

agent editor:
    """Tightens prose."""
    system = "You are a meticulous editor."
    tools = [word_count]

editor("Rewrite this in under 20 words.", text=draft)
```

## Install and run

```sh
make install                      # to $GOBIN or $GOPATH/bin
make install BINDIR=/usr/local/bin
# or: go install github.com/agentlanguage/alang/cmd/alang@latest

export ANTHROPIC_API_KEY=...      # for Claude models
export GEMINI_API_KEY=...         # for Gemini models (optional)
alang                             # REPL
alang examples/tour.al
```

`make test`, `make check` (vet and tests) and `make uninstall` are also
available.

REPL commands are `:help`, `:env`, `:load FILE`, `:trace on|off`, `:cancel`
and `:quit`. `exit()` (or Ctrl-D) also leaves the REPL. A line ending in `:` starts a block, which ends at the next
blank line. Ctrl-C cancels the running evaluation. Tool calls made by agents
are traced to stderr.

### Models

Agents use `claude-opus-5` unless they set `model`. Set `ALANG_MODEL` to
change the default for a session. Any model whose name starts with `gemini-`
runs on Google's Gemini API, so one program can mix providers:

```python
agent drafter:
    model = "gemini-pro-latest"
    system = "Write a first draft."

agent reviewer:
    model = "claude-opus-5"
    system = "Review the draft and fix mistakes."

pipeline(drafter, reviewer)("an intro to MCP")
```

Gemini models map `effort` to Gemini's thinking level.

## The language

### Expressions

| Feature | Example |
|---|---|
| Arithmetic (Python semantics) | `7 // 2`, `-7 % 3`, `2 ** 10`, `7 / 2` |
| Chained comparisons | `0 < x <= 10` |
| Membership and identity | `x in xs`, `k not in d`, `v is None` |
| Boolean operators | `and`, `or`, `not` |
| Ternary | `"big" if n > 10 else "small"` |
| Lambda | `lambda x, y=1: x + y` |
| Slicing | `xs[1:]`, `s[::-1]` |
| Comprehensions | `[x * x for x in xs if x > 0]`, `{k: v for k, v in pairs}` |
| Generator arguments | `sum(x for x in xs)` |
| Spreads | `[*a, *b]`, `{**d, "k": 1}`, `f(*args)` |
| Dict merge | `config \| {"model": "claude-sonnet-5"}` |
| Pipe | `xs \|> map(f) \|> sum` |

The pipe passes the left side as the first argument: `x |> f(a)` means
`f(x, a)`, and `x |> f` means `f(x)`. Builtins take their data first so they
chain well: `map(xs, f)`, `filter(xs, f)`, `reduce(xs, f, init)`. The Python
order `map(f, xs)` also works.

### Bindings and functions

```python
x = 1
a, b = pair            # destructuring
lo, hi = 1, 2          # a bare tuple is a list

def area(w: float, h: float = 1.0) -> float:
    w * h              # the last expression is the return value

def classify(n):
    if n < 0:
        return "negative"   # early return
    "non-negative"
```

Values are immutable. `d.k = 1` and `xs[0] = 1` are syntax errors; build new
values with `|`, spreads or comprehensions. Names can be rebound. Also
available: `for` loops, `if`/`elif`/`else`, `pass`, `*args`, keyword
arguments, closures and decorators.

### Templates

f-strings build context. Besides `{expr}` they support `{expr!r}`, loops
and conditionals:

```python
prompt = f"""
    Review these files for {focus}:
    {for f in files}
    ## {f.path}
    {read(f.path)}
    {end}
    {if strict}
    Flag every issue, however small.
    {else}
    Only flag real bugs.
    {end}
    """
```

Triple-quoted strings are dedented. A line that holds only a control tag is
removed together with its newline. Write a literal brace as `{{` or `}}`.

### Tools

Any function can be a tool. Type annotations become the JSON schema, the
docstring becomes the description, and a Google-style `Args:` section
describes each parameter:

```python
@tool
def search(query: str, limit: int = 5) -> list:
    """Searches the knowledge base.

    Args:
        query: what to look for
        limit: maximum number of results
    """
    ...
```

`@tool("description")` and `tool(fn, name=..., description=...)` also work.
A plain `def` passed in an agent's `tools` is converted automatically.

### Agents

```python
agent researcher:
    """Finds facts."""                  # the description, shown when delegated to
    system = "You are a careful researcher."
    tools = [search, fs]                # tools, functions, agents, swarms, MCP servers
    model = "claude-opus-5"
    max_turns = 20
    max_tokens = 16000
    effort = "high"                     # low | medium | high | xhigh | max
```

`agent NAME:` is shorthand for `NAME = agent(name="NAME", ...)`.

- `researcher("question", topic="x")` runs a stateless task. Keyword arguments
  are added to the prompt as `<topic>…</topic>` sections.
- `researcher.chat("…")` keeps the conversation going. Use `.history` and
  `.reset()` to inspect and clear it.
- `researcher.with(model="claude-sonnet-5")` returns a modified copy.
- `system` can be a function of the prompt, re-rendered on every run.
- An agent listed in another agent's `tools` becomes a delegation tool.

### Swarms

```python
swarm review:
    agents = [security, style, perf]
    mode = "parallel"          # pipeline | parallel | supervisor | roundrobin
    combine = summarizer       # optional: an agent or a function of the results dict
```

There are also shorthand constructors:

- `pipeline(a, b, c)` passes each output to the next member.
- `parallel(a, b, combine=f)` gives every member the same input and returns a
  dict of results, or `combine`'s output if set.
- `supervisor(lead, w1, w2)` lets the lead delegate to the workers as tools.
- `swarm(agents=[a, b], mode="roundrobin", rounds=2)` runs a turn-taking
  discussion.

`pmap(xs, f, limit=n)` maps a function over a list in parallel. It is useful for
fanning work out to agents.

### Concurrency

`spawn` fans work out and `await` fans it back in. Values are immutable, so
spawned tasks can't interfere with each other.

```python
# fan out over data, fan in to a list
summaries = await [spawn summarizer(d) for d in docs]

# fan out to different agents, fan in to a dict
r = await {"news": spawn news(topic), "papers": spawn papers(topic)}
r.news

# a future is a value: start now, collect later
job = spawn researcher("deep question")
...
answer = await job
```

- `spawn EXPR` starts `EXPR` concurrently and returns a future at once. Like
  `lambda`, it takes everything to its right, so
  `spawn fetch(u) |> summarize` runs the whole pipeline in the background.
  The task sees variables as they were when it was spawned, so spawning in a
  loop is safe.
- `await x` or `await(x, timeout=secs)` waits for a future, or for every
  future inside a list or dict (nested too), and returns the same structure
  with the values filled in. Other values pass through unchanged.
- `race(f1, f2, ...)` returns the first successful result and cancels the
  rest. Arguments can be futures or zero-argument functions.
- `as_completed([...])` yields results as they finish:
  `for r in as_completed(fs): ...`. With a dict, it yields `[key, value]`
  pairs.
- `pmap(xs, f, limit=4)` maps in parallel with bounded concurrency.
- Futures have `.done` and `.cancel()`.

Failures follow errgroup semantics. When one task in an `await`,
`as_completed` or `pmap` fails, its siblings are cancelled and the error is
raised. A timeout cancels whatever it was waiting for. To keep going past
failures, wrap tasks with `try`:
`await [spawn try(lambda: agent(d), None) for d in docs]`. Parallel swarms
use the same cancellation.

In the REPL, a spawned task keeps running after its line finishes. Ctrl-C
cancels the line being evaluated, and `:cancel` stops all background tasks.
Inside an agent turn, tool calls already run concurrently.

### Filesystem and shell tools

`fs(root)` returns a toolset with `read_file(path, start_line, end_line)`,
`list_dir(path)`, `find_files(pattern, path)` and `grep(pattern, path, glob)`.
`fs(root, write=True)` adds `write_file(path, content)` and
`edit_file(path, old_text, new_text, replace_all)`, and creates `root` if it
doesn't exist. Every path is confined to `root`: `..`, absolute paths
elsewhere and symlinks that lead outside are all rejected.

```python
repo = fs(".")
repo.grep("TODO", glob="*.go")           # call a tool directly

agent reviewer:
    tools = [repo]                       # all the read tools

agent scribe:
    tools = [repo.only("read_file"), fs("out", write=True).only("write_file")]
```

`bash` is a built-in tool that runs a command with `bash -c` and returns its
combined output, with `[exit status N]` appended when the command fails.
Call it directly as `bash("make test")`, or give it to an agent with
`tools = [bash]`. `bash.with(cwd="dir", timeout=30)` makes a configured copy
(the default timeout is two minutes). Unlike `fs`, bash is not confined to a
directory, so only give it to agents you trust with your shell.

Toolsets work like MCP servers: `.tools`, `.only(...)`, and `ts.tool_name(...)` for
calling a tool directly. See `examples/files.al`.

### MCP

```python
mcp memory:
    command = "npx"
    args = ["-y", "@modelcontextprotocol/server-memory"]
    env = {"MEMORY_FILE_PATH": "/tmp/memory.json"}

mcp remote:
    url = "https://example.com/mcp"
    headers = {"Authorization": f"Bearer {env('TOKEN')}"}

memory.read_graph()                      # call a tool directly (- may be written _)
agent a:
    tools = memory.only("search_nodes")  # or tools = [memory] for all of them
```

Connections close when the interpreter exits, or explicitly with `memory.close()`.

### Builtins

The table lists the global functions:

| Area | Functions |
|---|---|
| Output and types | `print`, `repr`, `str`, `int`, `float`, `bool`, `list`, `dict`, `type`, `len` |
| Sequences | `range`, `map`, `pmap`, `filter`, `reduce`, `sum`, `min`, `max`, `sorted`, `reversed`, `enumerate`, `zip`, `any`, `all`, `flatten`, `join`, `split`, `partial` |
| Dicts | `keys`, `values`, `items`, `get` |
| Numbers | `abs`, `round` |
| Data and I/O | `json`, `parse_json` (accepts fenced model output), `read`, `write`, `env`, `now`, `sleep`, `input`, `load` |
| Control | `try(f, fallback)`, `error`, `assert`, `exit(code=0)` |
| Concurrency | `await`, `race`, `as_completed`, `pmap` (plus the `spawn` keyword) |
| Agents | `agent`, `tool`, `swarm`, `pipeline`, `parallel`, `supervisor`, `roundrobin`, `mcp`, `fs(root, write=)`, `bash`, `llm(prompt, system=, model=)` |

Strings have the usual methods (`upper`, `lower`, `strip`, `split`, `replace`,
`startswith`, `find`, `splitlines` and others). Dicts have `get`, `keys`,
`values` and `items`, and you can read a dict key as `d.key`.

## Editor support

`editors/vscode` contains a syntax-highlighting extension for `.al` files
that works in VS Code and in VS Code forks such as Antigravity. See
[editors/vscode/README.md](editors/vscode/README.md) for install steps.

## Embedding

```go
provider := llm.NewRouter(llm.NewAnthropic()).Route("gemini-", llm.NewGemini(nil))
in := lang.New(provider)
defer in.Close()
v, err := in.Eval(ctx, `agent a:
    system = "hi"
a("hello")`)
```

`llm.Provider` is a single-method interface, so you can plug in other
backends or a scripted fake for tests (see `lang/lang_test.go`).

## Notes

- **Refusal fallback.** Requests opt into the API's server-side fallback
  (`server-side-fallback-2026-07-01` with `fallbacks: "default"`). If the
  primary model declines a request, the API retries it on a fallback model
  within the same call. To turn this off, remove the `Betas` and `Fallbacks`
  fields in `llm/anthropic.go`. If a request is still refused, the error
  includes the refusal category and explanation.
- An agent's tool calls in one turn run concurrently. The interpreter
  environment is safe for this.
