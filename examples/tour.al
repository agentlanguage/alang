# A tour of alang's core language. Runs without an API key.

# values are immutable; the last expression in a block is its value
def fib(n):
    n if n < 2 else fib(n - 1) + fib(n - 2)

squares = [x * x for x in range(10) if x % 2 == 0]
print("squares:", squares)

# data-first builtins compose with the pipe: x |> f(a) == f(x, a)
total = range(1, 11) |> filter(lambda n: n % 3 == 0) |> map(fib) |> sum
print("sum of fib(3), fib(6), fib(9):", total)

# functional update instead of mutation
base = {"model": "claude-opus-5", "temperature": 0}
fast = base | {"model": "claude-haiku-4-5"}
print(base.model, "->", fast.model)

# destructuring and multiple return values
def min_max(xs):
    return min(xs), max(xs)

lo, hi = min_max([7, 2, 9, 4])
print(f"range: {lo}..{hi}")

# templates: f-strings with loops and conditionals, made for building context
tasks = [{"title": "write docs", "done": True}, {"title": "ship", "done": False}]
report = f"""
    Status ({len(tasks)} tasks):
    {for t in tasks}
    - [{"x" if t.done else " "}] {t.title}
    {end}
    {if all(t.done for t in tasks)}
    All done!
    {else}
    Remaining: {join([t.title for t in tasks if not t.done], ", ")}
    {end}
    """
print(report)

# errors are values you can recover from
print(try(lambda: parse_json("not json"), lambda e: f"recovered: {e}"))
