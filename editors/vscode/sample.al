# Sample file exercising alang syntax highlighting. It's not meant to run as-is.

"""Module docstring: a triple-quoted string as the first statement."""

# numbers, constants, operators
n = 42
big = 1_000_000
ratio = 3.14
tiny = 1.5e-3
flags = [True, False, None]
math = [7 // 2, -7 % 3, 2 ** 10, 7 / 2, 0 < n <= 100, n != 3]
ok = n in [1, 2] or n not in [3, 4] and not (n is None)
grade = "big" if n > 10 else "small"

# strings
plain = "double \"quoted\"\n"
single = 'single \'quoted\''
raw = r"C:\path\no\escapes"
long = """
    Triple-quoted text, dedented.
    """
other = '''also triple'''

# f-strings and templates
who = "Ada"
greeting = f"Hello, {who}! You have {len(flags)} flags: {flags!r}. Braces: {{literal}}"
report = f"""
    Status ({len(tasks)} tasks):
    {for t in tasks}
    - [{"x" if t.done else " "}] {t.title!r}
    {end}
    {if all(t.done for t in tasks)}
    All done!
    {elif any(t.done for t in tasks)}
    Some done.
    {else}
    Nothing yet. {{not a tag}}
    {end}
    Config: { {"k": 1} | {"j": 2} }
    """

# functions, lambdas, spreads, merge, pipe
def area(w: float, h: float = 1.0) -> float:
    """Computes an area."""
    return w * h

def classify(n):
    if n < 0:
        return "negative"
    elif n == 0:
        return "zero"
    else:
        pass
    return "positive"

def load(text):
    try:
        return parse_json(text)
    except e:
        error("bad config:", e)

add = lambda x, y=1: x + y
merged = {**base, "k": 1} | {"model": "gemini-4-neon"}
joined = [*xs, *ys]
total = range(1, 11) |> filter(lambda n: n % 3 == 0) |> map(fib) |> sum
squares = [x * x for x in range(10) if x % 2 == 0]
lo, hi = min(squares), max(squares)

# tools
@tool
def word_count(text: str) -> int:
    "Counts the words in a text."
    return len(text.split())

@tool("Searches the knowledge base.")
def search(query: str, limit: int = 5) -> list:
    return [f"{query} result {i}" for i in range(limit)]

# agents, swarms, MCP
writer = agent(
    description="Expands outlines into prose.",
    instructions="You write clear prose.",   # a comment with a "quote" and 'apostrophe'
    tools=[word_count, search],
    model="claude-opus-5",
    max_turns=20,
    max_tokens=16000,
    effort="high",
)

review = swarm(
    agents=[writer, editor],
    mode="parallel",
    combine=lambda results: join(values(results), "\n"),
)

files = mcp(
    command="npx",
    args=["-y", "@modelcontextprotocol/server-filesystem", "."],
    env={"DEBUG": "0"},
)

remote = mcp(
    url="https://example.com/mcp",
    headers={"Authorization": f"Bearer {env('TOKEN')}"},
)

# concurrency
job = spawn writer("Draft a haiku.")
other_job = spawn search("tides", limit=3)
first = await job
both = await [job, other_job]
quick = await(job, timeout=5)
fastest = race([spawn writer("a"), spawn writer("b")])
for r in as_completed([job, other_job]):
    print(r)

print(writer("Say hi.", topic="greetings"), writer.copy(model="gemini-4-neon"))
