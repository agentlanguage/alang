# Concurrency: spawn fans out, await fans in. Runs without an API key;
# swap fetch() for an agent call and the shape stays the same.

def fetch(name, secs=0.2):
    sleep(secs)
    return f"{name}: ok"

# fan out over data, fan in to a list (all three run at once: ~0.2s)
services = ["db", "cache", "queue"]
print(await [spawn fetch(s) for s in services])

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
jobs = [
    spawn fetch("c", secs=0.3),
    spawn fetch("a", secs=0.1),
    spawn fetch("b", secs=0.2),
]
for r in as_completed(jobs):
    print("done:", r)

# first success wins; the losers are cancelled
fastest = race(
    spawn fetch("primary", secs=1),
    spawn fetch("replica", secs=0.1),
)
print(fastest)

# bounded parallelism for large fan-outs
done = (
    range(8)
    |> pmap(lambda i: fetch(f"job{i}", secs=0.1), limit=4)
    |> len
)
print(done)

# deadlines and failure handling compose
try:
    hung = spawn fetch("hung", secs=10)
    print(await(hung, timeout=0.2))
except e:
    print("gave up:", e)

# catch inside a task, and its failure doesn't cancel the others
def flaky():
    try:
        error("flaky")
    except:
        return "default"

print(await [spawn flaky(), spawn fetch("fine")])
