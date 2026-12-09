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
	"bytes"
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentlanguage/alang/internal/llm"
)

// concurrencyProbe installs work(x, ms=10): it sleeps, then returns x. It
// fails for x == "boom", and records the peak number of calls in flight.
func concurrencyProbe(in *Interp) (peak *atomic.Int64, cancelled *atomic.Int64) {
	var cur atomic.Int64
	peak, cancelled = new(atomic.Int64), new(atomic.Int64)
	in.def("work", func(ctx context.Context, args []Value, kw *Dict) (Value, error) {
		n := cur.Add(1)
		defer cur.Add(-1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		ms, _ := kwArg(kw, "ms", int64(10)).(int64)
		select {
		case <-time.After(time.Duration(ms) * time.Millisecond):
		case <-ctx.Done():
			cancelled.Add(1)
			return nil, ctx.Err()
		}
		if args[0] == "boom" {
			return nil, fmt.Errorf("boom")
		}
		return args[0], nil
	})
	return peak, cancelled
}

func TestSpawnAwait(t *testing.T) {
	in := New(nil)
	peak, _ := concurrencyProbe(in)
	start := time.Now()
	v := eval(t, in, `await [spawn work(i, ms=50) for i in range(10)]`)
	if Repr(v) != "[0, 1, 2, 3, 4, 5, 6, 7, 8, 9]" {
		t.Errorf("got %s", Repr(v))
	}
	if peak.Load() != 10 {
		t.Errorf("peak concurrency = %d, want 10", peak.Load())
	}
	if d := time.Since(start); d > 400*time.Millisecond {
		t.Errorf("took %v; tasks did not run concurrently", d)
	}

	// fan-in over dicts and nested structures, non-futures pass through
	v = eval(t, in, `
r = await {"a": spawn work("x"), "b": [spawn work("y"), 3], "c": "plain"}
r`)
	if Repr(v) != `{"a": "x", "b": ["y", 3], "c": "plain"}` {
		t.Errorf("dict fan-in: %s", Repr(v))
	}

	// futures are values: start now, collect later
	v = eval(t, in, `
f = spawn work("later")
mid = f.done
[mid, await f, f.done]`)
	if Repr(v) != `[False, "later", True]` {
		t.Errorf("future lifecycle: %s", Repr(v))
	}
	if v := eval(t, in, `await(spawn work(1), timeout=1)`); v != int64(1) {
		t.Errorf("call form: %v", v)
	}
}

func TestSpawnSnapshotsScope(t *testing.T) {
	in := New(nil)
	concurrencyProbe(in)
	// the loop rebinds i; each task must see the value at spawn time
	v := eval(t, in, `
fs = []
for i in range(5):
    fs = fs + [spawn work(i * 10, ms=20)]
await fs`)
	if Repr(v) != "[0, 10, 20, 30, 40]" {
		t.Errorf("got %s", Repr(v))
	}
	// inside functions too
	v = eval(t, in, `
def fan(xs):
    return await [spawn work(x + 1) for x in xs]
fan([1, 2, 3])`)
	if Repr(v) != "[2, 3, 4]" {
		t.Errorf("got %s", Repr(v))
	}
}

func TestAwaitErrorsCancelSiblings(t *testing.T) {
	in := New(nil)
	_, cancelled := concurrencyProbe(in)
	_, err := in.Eval(context.Background(), `await [spawn work("boom", ms=5), spawn work(1, ms=5000), spawn work(2, ms=5000)]`)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
	waitFor(t, func() bool { return cancelled.Load() == 2 })

	start := time.Now()
	_, err = in.Eval(context.Background(), `await(spawn work(1, ms=5000), timeout=0.05)`)
	if err == nil || !strings.Contains(err.Error(), "timed out") || time.Since(start) > time.Second {
		t.Fatalf("timeout err = %v after %v", err, time.Since(start))
	}
	waitFor(t, func() bool { return cancelled.Load() == 3 })

	// try/except composes with spawn: failures become values
	v := eval(t, in, "def safe(x):\n    try:\n        return work(x)\n    except:\n        return 'fallback'\nawait [spawn safe(\"boom\"), spawn work(\"ok\")]")
	if Repr(v) != `["fallback", "ok"]` {
		t.Errorf("got %s", Repr(v))
	}
}

func TestRace(t *testing.T) {
	in := New(nil)
	_, cancelled := concurrencyProbe(in)
	v := eval(t, in, `race(spawn work("slow", ms=5000), spawn work("fast", ms=5))`)
	if v != "fast" {
		t.Errorf("race = %v", v)
	}
	waitFor(t, func() bool { return cancelled.Load() == 1 })
	// failures are skipped; functions are spawned
	if v := eval(t, in, `race([lambda: work("boom", ms=1), lambda: work("ok", ms=20)])`); v != "ok" {
		t.Errorf("race skipping failure = %v", v)
	}
	if _, err := in.Eval(context.Background(), `race(spawn work("boom"), spawn work("boom"))`); err == nil || !strings.Contains(err.Error(), "all tasks failed") {
		t.Errorf("all failed: %v", err)
	}
}

func TestAsCompleted(t *testing.T) {
	in := New(nil)
	var out bytes.Buffer
	in.Out = &out
	concurrencyProbe(in)
	eval(t, in, `
for r in as_completed([spawn work("c", ms=60), spawn work("a", ms=5), spawn work("b", ms=30)]):
    print(r)
for k, v in as_completed({"x": spawn work(1, ms=30), "y": spawn work(2, ms=1)}):
    print(k, v)
print(sorted(list(as_completed([spawn work(2), spawn work(1)]))))
print([r * 2 for r in as_completed([spawn work(5)])])
`)
	if want := "a\nb\nc\ny 2\nx 1\n[1, 2]\n[10]\n"; out.String() != want {
		t.Errorf("got %q, want %q", out.String(), want)
	}
}

func TestPmapLimit(t *testing.T) {
	in := New(nil)
	peak, cancelled := concurrencyProbe(in)
	v := eval(t, in, `range(12) |> pmap(lambda x: work(x * x), limit=3)`)
	if Repr(v) != "[0, 1, 4, 9, 16, 25, 36, 49, 64, 81, 100, 121]" {
		t.Errorf("got %s", Repr(v))
	}
	if peak.Load() != 3 {
		t.Errorf("peak = %d, want 3", peak.Load())
	}
	_, err := in.Eval(context.Background(), `pmap(["boom", "a", "b"], lambda x: work(x, ms=1 if x == "boom" else 5000))`)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("err = %v", err)
	}
	waitFor(t, func() bool { return cancelled.Load() == 2 })
}

func TestConcurrentAgents(t *testing.T) {
	var mu sync.Mutex
	var cur, peak int
	slow := llm.ProviderFunc(func(ctx context.Context, req llm.Request) (*llm.Result, error) {
		mu.Lock()
		cur++
		peak = max(peak, cur)
		mu.Unlock()
		time.Sleep(30 * time.Millisecond)
		mu.Lock()
		cur--
		mu.Unlock()
		return &llm.Result{Text: req.System + ":" + req.Prompt}, nil
	})
	in := New(slow)
	v := eval(t, in, `
summarizer = agent(instructions="sum")
critic = agent(instructions="crit")
docs = ["d1", "d2", "d3"]
summaries = await [spawn summarizer(d) for d in docs]
both = await {"s": spawn summarizer("x"), "c": spawn critic("x")}
[summaries, both]`)
	if Repr(v) != `[["sum:d1", "sum:d2", "sum:d3"], {"s": "sum:x", "c": "crit:x"}]` {
		t.Errorf("got %s", Repr(v))
	}
	if peak != 3 {
		t.Errorf("peak concurrent agent runs = %d, want 3", peak)
	}
}

func TestSpawnSyntax(t *testing.T) {
	for _, src := range []string{
		"spawn = 1",
		"await spawn",
	} {
		if _, err := Parse(src); err == nil {
			t.Errorf("%q: expected a parse error", src)
		}
	}
	// await stays usable as a plain name-call and in pipes
	in := New(nil)
	concurrencyProbe(in)
	if v := eval(t, in, `[spawn work(1), spawn work(2)] |> await |> sum`); v != int64(3) {
		t.Errorf("pipe: %v", v)
	}
	if v := eval(t, in, `await spawn work(1) + work(2) |> str`); v != "3" {
		t.Errorf("spawn precedence: %v", v)
	}
	if v := eval(t, in, `await [spawn work(1) if True else 0, spawn work(2)]`); Repr(v) != "[1, 2]" {
		t.Errorf("spawn in list: %v", Repr(v))
	}
	if v := eval(t, in, `repr(spawn work(1)).startswith("<future")`); v != true {
		t.Errorf("repr: %v", v)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
