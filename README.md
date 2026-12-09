# <img src="playground/logo.svg" alt="" width="40" align="top"> Alang

A small language for coding agents, so that they can compose agentic
execution. A coding agent writes the agents, their tools and how they work
together as a short program that is easy to read, check and run. It looks
like Python, but it is functional. Values never change, and data flows
through pipes. Agents, tools, prompt templates and MCP servers are built in.

Alang is functional but not pure. Functions are values (lambdas, closures,
`partial`), and there is no `while`, `break` or class; you use comprehensions,
pipes and recursion instead. Side effects are not restricted, though: `print`,
file and shell tools, and agent calls can happen anywhere, and a name can be
rebound to a new value.

[Getting started](#getting-started) ·
[The language](#the-language) ·
[Permissions](#permissions) ·
[Composing agents](#composing-agents) ·
[Builtins](#builtins) ·
[What you can and can't build today](#what-you-can-and-cant-build-today) ·
[Roadmap](#roadmap) ·
[History](#history) ·
[License](#license)

```python
@tool
def word_count(text: str) -> int:
    "Counts the words in a text."
    return len(text.split())

editor = agent(
    description="Tightens prose.",
    instructions="You are a meticulous editor.",
    tools=[word_count],
)

draft = read("draft.md")

# text= is added to the prompt as a <text>...</text> section
editor("Rewrite the text in under 20 words.", text=draft)
```

## Getting started

### Try it in your browser

The [playground](https://agentlanguage.github.io/alang/) runs Alang in your
browser, with lessons that walk through the language and a trace that shows
what each agent does. It works offline with a demo model, or with your own
API key.

### Install and run

```sh
go install github.com/agentlanguage/alang/cmd/alang@latest   # or: make install

export ANTHROPIC_API_KEY=...     # for Claude
export GEMINI_API_KEY=...        # for Gemini (optional)
alang                            # start the REPL
alang examples/agents            # run a program (every .al file in the folder)
```

In the REPL, type `:help` for commands and `exit()` or Ctrl-D to leave.
Ctrl-C stops whatever is running.

Agents use Claude Opus 5 by default. Set `model` on an agent, or the
`ALANG_MODEL` environment variable, to pick another. Three models are allowed:
`claude-opus-5`, `gemini-4-hydrogen` and `gemini-4-neon`; asking for any other
model is an error.

### Editor support

There is a syntax-highlighting extension for VS Code and editors based on
it, such as Antigravity. See [editors/vscode](editors/vscode/README.md).

## The language

This is a quick tour. See [SPEC.md](SPEC.md) for the full specification.

### Basics

If you know Python, you can read Alang. The differences that matter:

```python
def classify(n):
    if n < 0:
        return "negative"
    return "positive"                # functions need return; otherwise None

config = base | {"retries": 3}       # build new values; nothing changes in place
total = [1, 2, 3] |> map(lambda n: n * 2) |> sum    # x |> f(a) means f(x, a)

def load(text):
    try:
        return parse_json(text)
    except e:                        # e is the error message
        return {}
```

There is no `while`, `break` or class: use `for`, comprehensions and
recursion. [examples/errors](examples/errors/main.al) shows retries and
fallbacks.

### Templates

f-strings can branch and loop, which makes them a natural way to build an
agent's context from data:

```python
def support_instructions(customer):
    return f"""
    You are a support agent for Acme. Be brief and friendly.

    Customer: {customer.name}, {customer.plan} plan
    {if customer.plan == "enterprise"}
    They have a 4-hour SLA: offer a call if the issue isn't solved quickly.
    {end}

    {if customer.orders}
    Recent orders:
    {for o in customer.orders}
    - #{o.id}: {o.item} ({o.status})
    {end}
    {else}
    They haven't ordered anything yet.
    {end}
    """

support = agent(instructions=support_instructions(ada))
support("Where's my monitor?")
```

For an enterprise customer with two orders, the instructions come out as:

```
You are a support agent for Acme. Be brief and friendly.

Customer: Ada, enterprise plan
They have a 4-hour SLA: offer a call if the issue isn't solved quickly.

Recent orders:
- #1042: keyboard (shipped)
- #1043: monitor (delayed)
```

Triple-quoted strings drop their common indentation, and lines that hold
only a `{for}`, `{if}`, `{else}` or `{end}` tag disappear from the output.
`instructions` can also be a function, which is called before every run, so
the context stays current:
`agent(instructions=lambda: support_instructions(lookup(customer_id)))`.

### Tools

Any function can be a tool an agent can call. Mark it with `@tool`: the type
hints and docstring become the schema the model sees, so it knows what the
tool does and how to call it. The agent decides when to call its tools,
runs them as often as it needs, and then answers:

```python
ORDERS = {
    "A-1001": {"item": "desk lamp", "status": "shipped", "eta": "Dec 12"},
    "A-1002": {"item": "office chair", "status": "processing", "eta": None},
}

@tool
def lookup_order(order_id: str) -> dict:
    """Looks up an order by its ID.

    Args:
        order_id: the order ID, such as A-1001
    """
    return get(ORDERS, order_id, {"error": f"no order {order_id}"})

support = agent(
    instructions="You answer questions about orders. Look them up; never guess.",
    tools=[lookup_order],
)

support("Where is my order A-1001, and when will A-1002 arrive?")
```

Here the agent calls `lookup_order` twice, once per order, and writes one
answer from the results. Tool parameters can also have default values:

```python
@tool
def search(query: str, limit: int = 5) -> list:
    """Searches the knowledge base.

    Args:
        query: what to look for
        limit: maximum number of results
    """
    pass   # look it up
```

Tools can also come from `fs(".")` ([Files and shell](#files-and-shell)),
`bash` (shell commands) and `mcp(...)` ([MCP](#mcp)), and an agent can be a
tool of another agent.

### Agents

```python
researcher = agent(
    description="Finds facts.",
    instructions="You are a careful researcher.",
    tools=[search],
    effort="high",
)
```

An agent is a value built from its settings. Pass them as keyword
arguments, or as a dict, which makes it easy to share settings:
`agent(base | {"instructions": "..."})`. An agent takes its name from the variable
it is assigned to.

* `researcher("question")` runs a task and returns the answer. Each call
  starts fresh.
* `researcher.chat("...")` keeps the conversation going between calls.
* `researcher.copy(model="gemini-4-neon")` makes a copy with some settings changed.
* An agent can be a tool of another agent, which lets it delegate.

### Swarms

Swarms combine agents. Build one from settings, like an agent, and pick a
`mode`:

```python
# each output feeds the next agent
swarm(agents=[drafter, reviewer], mode="pipeline")

# all run at once on the same input
swarm(agents=[security, style, perf], mode="parallel", combine=summarizer)

# splits the input into subtasks, runs them two at a time, then combines
swarm(
    agents=[researcher],
    mode="distribute",
    max_agents=5,
    max_concurrency=2,
    combine=writer,
)
```

### Concurrency

`spawn` starts work in the background and `await` collects the results:

```python
summaries = await [spawn summarizer(d) for d in docs]

job = spawn researcher("a deep question")
# ... other work ...
answer = await job
```

`race` returns whichever task finishes first, and `as_completed` hands you
results as they arrive. If one task fails, the others are cancelled. Catch
errors inside a task with `try`/`except` to keep going despite failures.

`as_completed` returns a stream. A `for` loop takes each result as soon as
it is ready, instead of waiting for the slowest. With a dict of tasks, it
yields `[key, result]` pairs:

```python
topics = ["tides", "rainbows", "auroras"]
jobs = {t: spawn explainer(f"Explain {t} in one sentence.") for t in topics}

for topic, answer in as_completed(jobs):
    print(f"{topic}: {answer}")      # fastest first
```

A stream can be read only once. `list(stream)` waits for all of it.

### Files and shell

```python
repo = fs(".")                       # read-only file tools, kept inside "."
repo.grep("TODO")

fixer = agent(tools=[fs(".", write=True), bash])
```

`fs` gives an agent tools to read, search and (with `write=True`) edit files,
without letting it reach outside the folder you choose. `bash` runs shell
commands. It has no such limits, so by default an agent asks before every
command and every file edit (see [Permissions](#permissions)).

### MCP

```python
memory = mcp(command="npx", args=["-y", "@modelcontextprotocol/server-memory"])

archivist = agent(tools=[memory])
```

Remote servers work too: set `url` instead of `command`.

### Code structure

```
myapp/
  main.al      # print(editor("Tighten this."))
  agents.al    # editor = agent(instructions="...", tools=[word_count])
  tools.al     # @tool  def word_count(text: str) -> int
```

A program is a folder. `alang myapp` (or
`alang myapp/main.al`) runs every `.al` file in it as one unit, so a name
defined in one file can be used in any other, whatever the file order, with
no imports. Alang parses every file first, then runs top-level statements in
dependency order. There are no namespaces, and subfolders are not loaded.

A library is a folder of definitions that other programs share. `load`
adds its names to the program:

```
textkit/
  tools.al     # @tool  def word_count(text: str) -> int
  agents.al    # editor = agent(instructions="...", tools=[word_count])
blog/
  main.al      # load("textkit")
               # print(editor(read("draft.md")))
```

Run `alang blog` from the folder that holds both: `load` paths are
relative to where you run `alang`, not to the file that calls it. See
[SPEC.md](SPEC.md) §5.4.

## Permissions

An agent asks before it makes a tool call that changes something. Reading
files never asks, and neither do your own `@tool` functions. Writing files,
running `bash` and calling MCP tools that aren't marked read-only do ask.
Mark your own tools with `@tool(effect="edit")` to make them ask too. By
default the question comes up in the terminal:

```python
fixer = agent(
    instructions="Make the failing test pass.",
    tools=[fs(".", write=True), bash],
)

fixer("go test ./... fails in parser_test.go; fix it.")
```

```
fixer wants to use bash (edit):
  {"command": "go test ./..."}
Allow? [y]es, [n]o, [a]lways for bash:
```

`a` allows that tool for the rest of the session. A denied call doesn't run,
and the agent is told it was denied, so it can try something else. With no
terminal (in CI, or with input piped in), such calls are denied.

### Effects

Every tool has an effect. `read` tools only look and never ask. `edit`
tools can change something and ask first:

| Effect | Tools |
|---|---|
| none | your own `@tool` functions, agents used as tools |
| `read` | `fs` reads (`read_file`, `list_dir`, `find_files`, `grep`), MCP tools marked read-only |
| `edit` | `fs` writes (`write_file`, `edit_file`), `bash`, other MCP tools, your tools marked `@tool(effect="edit")` |

### Bypassing approval

`permissions="bypass"` turns asking off for an agent. It is only allowed
when you run `alang --allow-bypass`.

`bypass` needs the flag so that a program, perhaps written by a coding
agent, can't switch approval off by itself. The person running it decides.

### Custom approvers

`approver=` takes a function that gets the request (a unique `id`, plus
`agent`, `tool`, `effect` and `input`) and returns `True` or `False`.

**Ask a person in your own words.** An approver can prompt with `input()`:

```python
def ask(req):
    print(f"{req.agent} wants to run: {req.input.command}")
    return input("Run it? [y/N] ") == "y"

ops = agent(tools=[bash], approver=ask)
```

**Let a model screen first, and escalate to a person.** Approvers are plain
functions, so they can call agents too:

```python
guard = agent(
    instructions="You review shell commands. Reply SAFE or UNSAFE and nothing else.",
)

def screened(req):
    verdict = guard(req.input.command)
    if "UNSAFE" not in verdict:
        return True
    return input(f"guard flagged {repr(req.input.command)}. Run anyway? [y/N] ") == "y"

ops = agent(tools=[bash], approver=screened)
```

Every decision shows up in the trace, so you can see what was allowed and
what was denied.

## Composing agents

Agents, swarms and functions are all values that take a prompt and return
text, so they plug into each other freely. A few patterns:

### Delegation

Give an agent other agents as tools, and it decides who to call and when:

```python
researcher = agent(
    description="Finds facts and cites sources.",
    tools=[search],
)
writer = agent(
    description="Turns notes into clear prose.",
)

editor_in_chief = agent(
    instructions="Plan the piece, delegate the research and writing, check the result.",
    tools=[researcher, writer],
)

editor_in_chief("A short explainer on how lithium batteries are recycled.")
```

### A review board built from data

Agents are values, so a comprehension can build a panel. A `parallel` swarm
runs them at once, and a moderator merges the critiques:

```python
def critic_for(role):
    return agent(
        name=role,
        instructions=f"You are a {role}. Critique the proposal in three bullets.",
    )

roles = ["skeptical_cfo", "security_engineer", "first_time_user"]
moderator = agent(
    instructions="Merge the critiques into a prioritized list.",
)

panel = swarm(
    agents=[critic_for(r) for r in roles],
    mode="parallel",
    combine=moderator,
)

panel(read("proposal.md"))
```

### Swarms inside swarms

A swarm can be a member of another swarm, and a plain function can be a
step:

```python
reviews = swarm(
    agents=[security, style, perf],
    mode="parallel",
    combine=judge,
)

def fix(draft):
    return fixer(
        "Apply the review.",
        draft=draft,
        review=reviews(draft),
    )

ship = swarm(agents=[drafter, fix], mode="pipeline")

ship("Add rate limiting to the login endpoint.")
```

### Map, then reduce

Fan out over documents four at a time, then pipe the summaries into one
agent:

```python
digest = (
    docs
    |> pmap(summarizer, limit=4)
    |> join("\n\n")
    |> analyst
)
```

### Refine until approved

Recursion gives you a critique loop with a budget:

```python
def refine(draft, rounds=3):
    verdict = critic(
        "Reply APPROVED, or list what to fix.",
        draft=draft,
    )
    if "APPROVED" in verdict or rounds == 0:
        return draft

    revised = writer(
        "Revise the draft.",
        draft=draft,
        feedback=verdict,
    )
    return refine(revised, rounds - 1)

refine(writer("Write a launch announcement for Alang."))
```

### Hedge across providers

Ask two models and keep whichever answers first, with a fallback if both
fail:

```python
q = "Summarize this incident report."
claude = spawn analyst(q)
gemini = spawn analyst.copy(model="gemini-4-neon")(q)

try:
    print(race(claude, gemini))
except e:
    print("both models failed:", e)
```

### Plan, fan out, combine

A `distribute` swarm has a lead agent split the task into subtasks, runs
them on its members in parallel, and has a `combine` agent merge the
results:

```python
planner = agent(
    instructions="Split the question into one subtask per country.",
)

team = swarm(
    mode="distribute",
    lead=planner,
    agents=[researcher],
    max_agents=5,
    max_concurrency=2,
    combine=writer,
)

team("Compare the energy policies of France, Germany and Japan.")
```

Without a `lead`, a default planner splits the task.

Every agent call shows up in the trace (`:trace on` in the REPL, or the
playground's Trace tab), so you can see who called whom and with what.

## Builtins

See [SPEC.md](SPEC.md) §15 for details.

### Output and conversion

| Builtin | Description |
|---|---|
| `print(*xs, sep=" ", end="\n")` | Writes values to stdout |
| `repr(x)` | The repr form of a value |
| `str(x)` | The display form of a value |
| `int(x)`, `float(x)`, `bool(x)` | Converts a value |
| `type(x)` | The type name of a value |
| `len(x)` | Length of a string, list or dict |
| `list(x)` | A list from an iterable |
| `dict(...)` | A dict from a dict, `[k, v]` pairs or keywords |

### Sequences

| Builtin | Description |
|---|---|
| `range([start,] stop[, step])` | A list of ints |
| `map(xs, f)` | Applies `f` to each element |
| `filter(xs, f)` | The elements for which `f` is true |
| `reduce(xs, f[, init])` | Folds a list from the left |
| `pmap(xs, f, limit=0)` | Parallel map, at most `limit` at once |
| `sum(xs[, start])` | Sum of numbers |
| `min(...)`, `max(...)` | Smallest or largest, with optional `key=` |
| `sorted(xs, key=None, reverse=False)` | A sorted list |
| `enumerate(xs, start=0)` | `[i, x]` pairs |
| `zip(*xss)` | Lists of corresponding elements |
| `any(xs)`, `all(xs)` | Whether any or all elements are true |
| `flatten(xss)` | Concatenates nested lists one level deep |
| `join(xs, sep="")` | Joins values into a string |
| `split(s[, sep])` | Splits a string on `sep` or whitespace |
| `partial(f, *args, **kw)` | A function with some arguments bound |

### Dicts and numbers

| Builtin | Description |
|---|---|
| `keys(d)`, `values(d)`, `items(d)` | A dict's keys, values or `[k, v]` pairs |
| `get(c, k, default=None)` | A dict key or list index, or `default` |
| `abs(x)` | Absolute value |
| `round(x[, digits])` | Rounds a number |

### Data and I/O

| Builtin | Description |
|---|---|
| `json(x, indent=0)` | Encodes a value as JSON |
| `parse_json(s)` | Parses JSON, ignoring Markdown code fences |
| `read(path)` | Reads a file |
| `write(path, text)` | Writes a file |
| `env(name[, default])` | An environment variable |
| `now([layout])` | The current local time as a string |
| `sleep(secs)` | Pauses |
| `input([prompt])` | Reads a line from stdin |
| `load(folder)` | Adds a folder's definitions to the program |

### Control

| Builtin | Description |
|---|---|
| `error(*parts)` | Raises an error |
| `assert(cond, msg="")` | Raises an error if `cond` is false |
| `exit(code=0)` | Ends the program |

### Agents and concurrency

| Builtin | Description |
|---|---|
| `tool(...)`, `@tool` | Makes a function a tool that models can call |
| `agent(...)` | Creates an agent |
| `swarm(...)` | Combines agents into a pipeline, parallel or distribute swarm |
| `mcp(...)` | Connects to an MCP server |
| `fs(root=".", write=False)` | File tools confined to a folder |
| `bash` | A tool that runs shell commands |
| `llm(prompt, instructions=..., model=...)` | A one-shot model completion |
| `await(x, timeout=...)` | Waits for spawned tasks |
| `race(t1, t2, ...)` | The first task to succeed; cancels the rest |
| `as_completed(tasks)` | Task results in the order they finish |

## What you can and can't build today

### You can build

* Assistants that use tools: your own functions, files in a folder you
  choose, shell commands, and MCP servers.
* Coding agents that read a code base, write docs, run tests and report
  what failed.
* Teams of agents: a lead that hands work to helpers, reviewers that run at
  the same time, step-by-step pipelines, and planners that split a big task
  into smaller ones.
* Agents that check their own work: they revise until a critic approves,
  retry when a call fails, switch to another model, or ask again when the
  answer is not valid JSON.
* Batch jobs that process many documents in parallel, with limits and
  timeouts.
* Chats that remember earlier messages while the program runs, and scripts
  that stop and ask a person for input.
* Programs that use Claude and Gemini together.

### You can't build yet

* Agents that call web APIs directly. There is no HTTP client yet. Use an
  MCP server or a shell command instead.
* Long-term memory. Chat history is lost when the program exits. You can
  save it to files or an MCP server yourself. There are no embeddings or
  vector search.
* Agents that work with images, audio or PDFs. Everything is text.
* Streaming or real-time agents. You get the answer when the agent is
  done, not word by word.
* Guaranteed structured output. You can ask for JSON and parse it, but the
  model is not forced to follow a schema.

## Roadmap

### Runtime and I/O

* **Workspace directory.** A setting (a flag or `ALANG_WORKSPACE`) for the
  folder a program works in. `fs`, `bash`, `read`, `write` and `load` would
  resolve paths against it instead of the current directory.
* **Custom storage.** Let `fs` and `read`/`write` run on other backends, such
  as memory, a database or cloud storage, behind one interface, so agents
  can work on files that aren't on local disk.
* **HTTP client.** A builtin for HTTP requests (`http.get`, `http.post`, …)
  that returns status, headers and body, and can be given to agents as a
  tool, with an allowlist of hosts it may reach.

### Security and permissions

* **Sandboxed file system.** Enforce the `fs` boundary in the operating
  system (a container, a chroot or a mount namespace) rather than only by
  checking paths, and add limits on file size and count.
* **Sandboxed bash.** Run `bash` in an isolated environment with no network
  by default, a read-only view of the workspace, and limits on CPU, memory
  and time, so it is safe to give to any agent.
* **Policy management.** One place to declare what a program and its agents
  may do: which tools, models, files, hosts and commands are allowed, with
  spending and rate limits, and which actions need a human to approve them.
  The runtime would enforce the policy and log every decision.
* **More human in the loop.** Agents already ask before risky tool calls
  (see [Permissions](#permissions)). Still to do: an `ask_human` tool an
  agent can call when it needs a clarification or a decision, letting a
  person edit a call's input before allowing it, allow and deny rules (such
  as `bash(go test *)`), a policy file that only the person running the
  program controls, and Allow/Deny buttons in the playground. With suspend
  and resume, a run could wait hours for a reply without staying open.

### Observability and durability

* **Run log.** A flag (`--log run.jsonl`) that writes every agent run,
  prompt, answer, tool call and error to a JSONL file, with timings.
* **Suspend and resume.** Record every effect (model calls, tools, MCP,
  `bash`, `read`, `write`, `input`, `now`) and its result in the run log.
  `--resume run.jsonl` reruns the program and returns logged results
  instead of repeating them, then continues live where the log ends. Ctrl-C
  or a `suspend()` builtin stops a run so it can be resumed later, and
  `input()` with no terminal could suspend until someone answers. Spawned
  tasks need log keys that don't depend on timing, and a resume should notice
  when the code has changed since the log was written.

## History

Alang started as a tool for teaching new programmers the basics of agentic
applications, such as agents, tools, prompts, and how agents work together.
Along the way, a second goal emerged, which was improving the security of
agentic systems with a minimal runtime that is easy to audit and trace.

The language is called Alang. It is named after Alan Turing.

## License

Apache 2.0. See [LICENSE](LICENSE).
