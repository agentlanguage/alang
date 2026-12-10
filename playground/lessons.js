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

// Lessons shown in the playground sidebar. Each has a chapter, a title, a
// short explanation (a small subset of Markdown: paragraphs, `code`,
// **bold**, and lines starting with "- ") and starter code.
//
// Every lesson must run with the offline demo model; `make playground-test`
// checks that.

export const lessons = [
  {
    chapter: "Basics",
    title: "Hello, alang",
    text: `
alang looks like Python. Press **Run** (or Ctrl+Enter) to run the program.

\`print\` writes a line to the output. The value of the last line is shown
at the end, after the \`⇒\` arrow.

Try changing the name and running it again.`,
    code: `name = "world"
print("Hello,", name)

"alang" + "!"
`,
  },
  {
    chapter: "Basics",
    title: "Values never change",
    text: `
Numbers, strings, lists and dicts work much as in Python, with one big
difference: a value can't be changed in place.

Instead of appending to a list or setting a key, you build a new value.
\`+\` joins lists and \`|\` merges dicts. You can still point a name at a
new value.

Dict keys can be read as attributes: \`config.model\`.`,
    code: `xs = [1, 2, 3]
ys = xs + [4]                   # a new list; xs is unchanged
print(xs, ys)

config = {"model": "fast", "retries": 1}
safer = config | {"retries": 3} # merge: the right side wins
print(config.retries, "->", safer.retries)

a, b = 10, 20                   # unpacking
print(a + b, 7 // 2, 7 % 2, 2 ** 10)
`,
  },
  {
    chapter: "Basics",
    title: "Functions and branches",
    text: `
\`def\` defines a function, and \`return\` gives back its result. A
function that ends without \`return\` returns \`None\`. Parameters can have
defaults, and calls can pass arguments by name. \`lambda\` writes a small
function inline.

\`if\`, \`elif\` and \`else\` choose which block runs. For short choices,
write \`A if condition else B\` on one line.`,
    code: `def classify(n):
    if n < 0:
        return "negative"
    elif n == 0:
        return "zero"
    return "positive"

def greet(name, punctuation="!"):
    return f"Hello, {name}{punctuation}"

double = lambda n: n * 2

print(classify(-5), classify(0), classify(7))
print(greet("Ada"), greet("Alan", punctuation="?"), double(21))

temperature = 31
"hot" if temperature > 25 else "mild"
`,
  },
  {
    chapter: "Basics",
    title: "Loops",
    text: `
\`for\` loops over lists, strings, ranges and dict items. There is no
\`while\`: use \`for\`, a comprehension, or recursion.

A comprehension builds a list from a loop in one expression.`,
    code: `scores = {"ada": 9, "alan": 4, "grace": 7}

for name, score in scores.items():
    if score > 5:
        print(name, "passed")

squares = [n * n for n in range(1, 6)]
print(squares)

def countdown(n):
    if n == 0:
        return ["liftoff"]
    return [n] + countdown(n - 1)

countdown(3)
`,
  },
  {
    chapter: "Basics",
    title: "Pipes",
    text: `
\`x |> f(a)\` means \`f(x, a)\`. Builtins take their data first, so pipes
read left to right like a recipe.

Here: take 1 to 10, keep the even numbers, square them, and add them up.`,
    code: `total = range(1, 11) \\
    |> filter(lambda n: n % 2 == 0) \\
    |> map(lambda n: n * n) \\
    |> sum
print("total:", total)

"  Hello Pipes  " |> lambda s: s.strip().upper()
`,
  },
  {
    chapter: "Basics",
    title: "Templates",
    text: `
f-strings insert values with \`{...}\`. They can also loop with
\`{for}\` … \`{end}\` and branch with \`{if}\` … \`{else}\` … \`{end}\`,
which makes them good for writing prompts.

Triple-quoted strings drop their shared indentation, and lines that hold
only a tag disappear.`,
    code: `tasks = [
    {"title": "write docs", "done": True},
    {"title": "ship it", "done": False},
]

report = f"""
    Status ({len(tasks)} tasks):
    {for t in tasks}
    - [{"x" if t.done else " "}] {t.title}
    {end}
    {if all(t.done for t in tasks)}
    All done!
    {else}
    Keep going.
    {end}
    """
print(report)
`,
  },
  {
    chapter: "Basics",
    title: "Errors",
    text: `
\`error(...)\` raises an error, which stops the program unless it is
caught.

\`try\`/\`except\` catches errors. If the \`try\` block fails, the \`except\`
block runs instead, and \`except e:\` names the error message.

Delete the \`try:\` and \`except\` lines at the bottom, and unindent
\`parse_json\`, to see an error stop the program.`,
    code: `def safe_divide(a, b):
    if b == 0:
        error("cannot divide", a, "by zero")
    return a / b

def divide_or_zero(a, b):
    try:
        return safe_divide(a, b)
    except e:
        print("caught:", e)
        return 0

print(divide_or_zero(10, 2))
print(divide_or_zero(1, 0))

try:
    parse_json("{not json")
except e:
    print("bad JSON:", e)
`,
  },
  {
    chapter: "Agents",
    title: "Tools",
    text: `
A **tool** is a function a model can call. Put \`@tool\` above a \`def\`.
The type hints and docstring become a schema that tells the model how to
call it.

Your program can call a tool directly too. The last line shows the schema
the model would see.`,
    code: `@tool
def add(a: int, b: int) -> int:
    """Adds two numbers.

    Args:
        a: the first number
        b: the second number
    """
    return a + b

print(add(2, 3))
print(add.name, "-", add.description)

add.schema
`,
  },
  {
    chapter: "Agents",
    title: "Your first agent",
    text: `
An **agent** is a model with instructions. Build one with \`agent(...)\`
and call it like a function to run a task. It takes its name from the
variable you assign it to.

Without an API key, agents talk to an offline **demo model** that replies
by describing what it got. Add a key under **Settings** to use Claude or
Gemini for real.

Open the **Trace** tab after running to see when the agent started and
finished.`,
    code: `poet = agent(
    description="Writes short poems.",
    instructions="You write haiku. Reply with the poem only.",
)

print(poet.name)
poet("autumn rain on a tin roof")
`,
  },
  {
    chapter: "Agents",
    title: "Agents with tools",
    text: `
Give an agent tools and the model decides when to call them. Each call
shows up in the **Trace**.

A real model reads the request and picks tools on its own. The demo
model just calls each tool in turn with the numbers in the prompt.

Keyword arguments become tagged sections of the prompt, so you can pass
data without string formatting.`,
    code: `@tool
def add(a: int, b: int) -> int:
    "Adds two numbers."
    return a + b

@tool
def multiply(a: int, b: int) -> int:
    "Multiplies two numbers."
    return a * b

calc = agent(
    instructions="You do arithmetic using your tools only.",
    tools=[add, multiply],
)

calc("What is (2 + 3) * 7? Use your tools.")
`,
  },
  {
    chapter: "Agents",
    title: "Settings and chats",
    text: `
Settings are just keyword arguments, so a dict can hold shared settings:
\`agent(base | {...})\`. \`.copy(...)\` makes a new agent with some
settings changed.

Calling an agent starts a fresh conversation every time. \`.chat(...)\`
keeps the conversation going, so the agent remembers earlier turns.
\`.history\` holds the transcript, and \`.reset()\` clears it.`,
    code: `base = {"model": "gemini-4-neon", "max_turns": 5}

critic = agent(base | {"instructions": "You find flaws."})
fan = critic.copy(instructions="You love everything.")
for a in [critic, fan]:
    print(a.name, "uses", a.model)

tutor = agent(instructions="You are a patient Spanish tutor.")
print(tutor.chat("How do I say 'good morning'?"))
print(tutor.chat("And 'good night'?"))

len(tutor.history)
`,
  },
  {
    chapter: "Permissions",
    title: "Effects",
    text: `
Some tools only look, others change things: they write files, run
commands or send messages. Every tool has an **effect** that says which:

- \`read\` tools only look, and run without asking.
- \`edit\` tools can change something, so an agent asks before calling them.
- Your own tools have no effect unless you give them one, so they never ask.

Built-in tools know their effect: \`fs\` reads are \`read\`, file writes and
\`bash\` are \`edit\`. Mark your own with \`@tool(effect=...)\`.

Run it and open the **Trace**: the agent searches and counts freely, but
its \`post\` call is denied, because the playground has no one to ask.

\`permissions="bypass"\` turns asking off, but a program can't switch it
on by itself: \`alang\` only allows it when the person running the program
passes \`--allow-bypass\`. The playground never allows it.`,
    code: `@tool(effect="read")
def search(query: str) -> str:
    "Searches the team wiki."
    return "3 pages about " + query

@tool
def word_count(text: str) -> int:
    "Counts the words in a text."
    return len(text.split())

@tool(effect="edit")
def post(message: str) -> str:
    "Posts a message to the team chat."
    return "posted: " + message

print(search.effect, word_count.effect, post.effect)

try:
    yolo = agent(tools=[post], permissions="bypass")
except e:
    print("refused:", e)

helper = agent(
    instructions="You help the team.",
    tools=[search, word_count, post],
)
helper("lunch plans")
`,
  },
  {
    chapter: "Permissions",
    title: "Approvers",
    text: `
An **approver** is a function that decides whether an agent may make an
\`edit\` call. It gets the request, with the \`tool\` name and its \`input\`,
and returns \`True\` to allow it or \`False\` to deny it.

Return \`{"allow": False, "message": ...}\` instead to tell the agent why.

On your computer, agents without an approver ask you in the terminal.`,
    code: `@tool(effect="edit")
def post(message: str) -> str:
    "Posts a message to the team chat."
    return "posted: " + message

def no_secrets(req):
    if "password" in req.input.message:
        return {"allow": False, "message": "Never post passwords"}
    return True

bot = agent(tools=[post], approver=no_secrets)
print(bot("Lunch is at noon"))
print(bot("The password is hunter2"))
`,
  },
  {
    chapter: "Teams",
    title: "Pipelines",
    text: `
A **swarm** combines agents. A swarm with \`mode="pipeline"\` passes each
agent's output to the next one, like an assembly line.

Run it and open the **Trace**: the bars run one after another.`,
    code: `outliner = agent(instructions="Turn the topic into a three-point outline.")
drafter = agent(instructions="Expand the outline into a short paragraph.")
editor = agent(instructions="Tighten the paragraph. Reply with the result only.")

write = swarm(
    agents=[outliner, drafter, editor],
    mode="pipeline",
)
write("why octopuses are clever")
`,
  },
  {
    chapter: "Teams",
    title: "Parallel",
    text: `
A swarm with \`mode="parallel"\` runs every agent at once on the same input
and returns a dict from agent name to answer.

Run it and open the **Trace**: the bars overlap, because the reviewers work
at the same time.

Pass \`combine=\` to merge the answers, with a function or another agent.`,
    code: `security = agent(instructions="Review code for security issues.")
style = agent(instructions="Review code for style.")
perf = agent(instructions="Review code for performance.")

review = swarm(agents=[security, style, perf], mode="parallel")
reports = review("def f(x): eval(x)")
for name, report in reports.items():
    print(name, "->", report)

summary = swarm(
    agents=[security, style],
    mode="parallel",
    combine=lambda r: join(values(r), "\\n---\\n"),
)
summary("def g(): pass")
`,
  },
  {
    chapter: "Teams",
    title: "Delegation",
    text: `
An agent can be a tool of another agent. Give a lead agent helpers in
\`tools=\`, and it decides whom to ask and what to ask them, then writes
the final answer.

In the **Trace**, the lead's bar spans the whole run, and each helper
runs inside it. The demo model simply asks every helper; a real model
decides whom to ask.

Give helpers a \`description\`: it tells the lead what each one is for.`,
    code: `writer = agent(
    description="Writes short ad copy.",
    instructions="You write ad copy.",
)
critic = agent(
    description="Points out weaknesses in copy.",
    instructions="You critique ad copy in one sentence.",
)
agency = agent(
    instructions="You run a small agency. Delegate, then decide.",
    tools=[writer, critic],
)

agency("Write a slogan for a bakery.")
`,
  },
  {
    chapter: "Teams",
    title: "Distribute",
    text: `
A swarm with \`mode="distribute"\` splits a big task into smaller ones and
hands each to a worker. A planner decides the split: pass your own agent as
\`lead=\`, or let alang use a default one.

- \`max_agents\` caps how many subtasks the planner may create.
- \`max_concurrency\` caps how many run at the same time.

The result is a list with the \`agent\`, \`task\` and \`output\` of every
subtask. Add a \`combine=\` agent to turn them into one answer. In the **Trace**, at most two
researchers run at once. The demo model makes one subtask per list item;
a real model decides how to split the task.`,
    code: `researcher = agent(instructions="Research the question. Be brief.")

team = swarm(
    agents=[researcher],
    mode="distribute",
    max_agents=4,
    max_concurrency=2,
)
results = team("""Research bike lanes in:
- Amsterdam
- Copenhagen
- Paris""")

for r in results:
    print(r.task, "->", r.output)

# combine writes one answer from all the results
writer = agent(instructions="Summarize the findings in three sentences.")
report = swarm(
    agents=[researcher],
    mode="distribute",
    max_concurrency=2,
    combine=writer,
)
report("""Research bike lanes in:
- Amsterdam
- Copenhagen""")
`,
  },
  {
    chapter: "Teams",
    title: "Concurrency",
    text: `
\`spawn\` starts work in the background and gives you a future right away.
\`await\` waits for results. Awaiting a list waits for everything in it.

\`as_completed(tasks)\` returns a **stream** of results in the order they
finish. A \`for\` loop takes each one as soon as it is ready. With a dict
of tasks, you get \`[key, result]\` pairs. A stream can be read only once.

\`race\` returns whichever task finishes first and cancels the rest. The
**Trace** timeline shows the tasks running side by side.`,
    code: `explainer = agent(instructions="Explain the topic in one sentence.")
topics = ["tides", "rainbows", "auroras"]

answers = await [spawn explainer(t) for t in topics]
print(len(answers), "answers, in order")

jobs = {t: spawn explainer(t) for t in topics}
for topic, answer in as_completed(jobs):     # fastest first
    print(f"{topic}: {answer}")

race([spawn explainer("sprinters"), spawn explainer("snails")])
`,
  },
  {
    chapter: "Next steps",
    title: "Beyond",
    text: `
You've seen the whole language. The command-line version can also:

- read and edit files with \`fs(".")\`,
- run shell commands with \`bash\`,
- connect to MCP servers with \`mcp(...)\`.

These need a real computer, so they are turned off here. Install alang
with \`go install github.com/agentlanguage/alang/cmd/alang@latest\` and
read SPEC.md for every detail.

The **Scratchpad** at the bottom of the lesson list is yours: write
anything you like there.`,
    code: `# your program here
def fib(n):
    return n if n < 2 else fib(n - 1) + fib(n - 2)

[fib(n) for n in range(15)]
`,
  },
];
