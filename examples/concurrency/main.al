# Concurrency: spawn fans out, await fans in. Runs without an API key;
# swap fetch() for an agent call and the shape stays the same.

def fetch(name, secs=0.2):
    sleep(secs)
    f"{name}: ok"

# fan out over data, fan in to a list (all three run at once: ~0.2s)
print(await [spawn fetch(s) for s in ["db", "cache", "queue"]])

# heterogeneous fan-out, fan in to a dict
report = await {
    "health": spawn fetch("health"),
    "metrics": spawn fetch("metrics", secs=0.3),
}
print(report.metrics)

# futures are ordinary values: start work now, collect it later
pending = spawn fetch("slow job", secs=0.5)
print("meanwhile...", pending.done)
print(await pending)

# spawn takes the whole expression to its right, pipes included
shout = spawn fetch("pipeline") |> (lambda s: s.upper())
print(await shout)

# stream results as they finish
for r in as_completed([spawn fetch("c", secs=0.3), spawn fetch("a", secs=0.1), spawn fetch("b", secs=0.2)]):
    print("done:", r)

# first success wins; the losers are cancelled
print(race(spawn fetch("primary", secs=1), spawn fetch("replica", secs=0.1)))

# bounded parallelism for large fan-outs
print(range(8) |> pmap(lambda i: fetch(f"job{i}", secs=0.1), limit=4) |> len)

# deadlines and failure handling compose
try:
    print(await(spawn fetch("hung", secs=10), timeout=0.2))
except e:
    print("gave up:", e)

# catch inside a task, and its failure doesn't cancel the others
def flaky():
    try:
        error("flaky")
    except:
        "default"

print(await [spawn flaky(), spawn fetch("fine")])
