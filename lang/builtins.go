package lang

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/agentlanguage/alang/llm"
)

// Version is the alang version.
const Version = "0.1.0"

func (in *Interp) def(name string, fn func(ctx context.Context, args []Value, kw *Dict) (Value, error)) {
	in.Builtins.Set(name, &Builtin{Name: name, Fn: fn})
}

// ExitError is returned by exit(). Hosts should stop and use Code as the
// exit status.
type ExitError struct{ Code int }

func (e *ExitError) Error() string { return fmt.Sprintf("exit(%d)", e.Code) }

func noKw(name string, kw *Dict) error {
	if kw != nil && kw.Len() > 0 {
		return fmt.Errorf("%s() takes no keyword arguments", name)
	}
	return nil
}

func nargs(name string, args []Value, lo, hi int) error {
	if len(args) < lo || (hi >= 0 && len(args) > hi) {
		switch {
		case lo == hi:
			return fmt.Errorf("%s() takes %d argument(s), got %d", name, lo, len(args))
		case hi < 0:
			return fmt.Errorf("%s() takes at least %d argument(s), got %d", name, lo, len(args))
		}
		return fmt.Errorf("%s() takes %d to %d arguments, got %d", name, lo, hi, len(args))
	}
	return nil
}

func kwArg(kw *Dict, name string, def Value) Value {
	if kw != nil {
		if v, ok := kw.m[name]; ok {
			return v
		}
	}
	return def
}

// fnFirst lets map/filter/reduce accept both data-first (pipe friendly)
// and Python's function-first argument order.
func fnFirst(args []Value) (Value, Callable, error) {
	if len(args) < 2 {
		return nil, nil, fmt.Errorf("expected a sequence and a function")
	}
	if f, ok := args[1].(Callable); ok {
		return args[0], f, nil
	}
	if f, ok := args[0].(Callable); ok {
		return args[1], f, nil
	}
	return nil, nil, fmt.Errorf("expected a function, got %s and %s", typeName(args[0]), typeName(args[1]))
}

func (in *Interp) installBuiltins() {
	call1 := func(ctx context.Context, f Callable, v Value) (Value, error) {
		return f.Call(ctx, []Value{v}, nil)
	}

	in.def("print", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		sep := Str(kwArg(kw, "sep", " "))
		end := Str(kwArg(kw, "end", "\n"))
		parts := make([]string, len(args))
		for i, a := range args {
			parts[i] = Str(a)
		}
		in.outMu.Lock()
		fmt.Fprint(in.Out, strings.Join(parts, sep)+end)
		in.outMu.Unlock()
		return nil, nil
	})
	in.def("repr", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("repr", args, 1, 1); err != nil {
			return nil, err
		}
		return Repr(args[0]), nil
	})
	in.def("str", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if len(args) == 0 {
			return "", nil
		}
		return Str(args[0]), nil
	})
	in.def("int", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("int", args, 1, 1); err != nil {
			return nil, err
		}
		switch v := args[0].(type) {
		case int64:
			return v, nil
		case float64:
			return int64(v), nil
		case bool:
			return int64(b2i(v)), nil
		case string:
			n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if err != nil {
				return nil, fmt.Errorf("invalid int: %s", quote(v))
			}
			return n, nil
		}
		return nil, fmt.Errorf("int() can't convert %s", typeName(args[0]))
	})
	in.def("float", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("float", args, 1, 1); err != nil {
			return nil, err
		}
		if s, ok := args[0].(string); ok {
			f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
			if err != nil {
				return nil, fmt.Errorf("invalid float: %s", quote(s))
			}
			return f, nil
		}
		if f, ok := toFloat(args[0]); ok {
			return f, nil
		}
		return nil, fmt.Errorf("float() can't convert %s", typeName(args[0]))
	})
	in.def("bool", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if len(args) == 0 {
			return false, nil
		}
		return truthy(args[0]), nil
	})
	in.def("type", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("type", args, 1, 1); err != nil {
			return nil, err
		}
		return typeName(args[0]), nil
	})
	in.def("len", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("len", args, 1, 1); err != nil {
			return nil, err
		}
		switch v := args[0].(type) {
		case string:
			return int64(len([]rune(v))), nil
		case *List:
			return int64(len(v.Elems)), nil
		case *Dict:
			return int64(v.Len()), nil
		}
		return nil, fmt.Errorf("object of type %s has no len()", typeName(args[0]))
	})
	in.def("list", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if len(args) == 0 {
			return NewList(), nil
		}
		items, err := iterate(args[0])
		if err != nil {
			return nil, err
		}
		return NewList(append([]Value(nil), items...)...), nil
	})
	in.def("dict", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		d := NewDict()
		if len(args) == 1 {
			switch src := args[0].(type) {
			case *Dict:
				d = src.copy()
			case *List:
				for _, e := range src.Elems {
					pair, ok := e.(*List)
					if !ok || len(pair.Elems) != 2 {
						return nil, fmt.Errorf("dict() expects [key, value] pairs")
					}
					k, err := dictKey(pair.Elems[0])
					if err != nil {
						return nil, err
					}
					d.set(k, pair.Elems[1])
				}
			default:
				return nil, fmt.Errorf("dict() can't convert %s", typeName(args[0]))
			}
		}
		if kw != nil {
			for _, k := range kw.keys {
				d.set(k, kw.m[k])
			}
		}
		return d, nil
	})
	in.def("range", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("range", args, 1, 3); err != nil {
			return nil, err
		}
		var b [3]int64
		b[2] = 1
		for i, a := range args {
			n, ok := a.(int64)
			if !ok {
				return nil, fmt.Errorf("range() expects ints")
			}
			b[i] = n
		}
		start, stop, step := int64(0), b[0], b[2]
		if len(args) >= 2 {
			start, stop = b[0], b[1]
		}
		if step == 0 {
			return nil, fmt.Errorf("range() step must not be zero")
		}
		var out []Value
		for i := start; (step > 0 && i < stop) || (step < 0 && i > stop); i += step {
			out = append(out, i)
		}
		return NewList(out...), nil
	})
	in.def("map", func(ctx context.Context, args []Value, kw *Dict) (Value, error) {
		xs, f, err := fnFirst(args)
		if err != nil {
			return nil, fmt.Errorf("map(): %v", err)
		}
		items, err := iterate(xs)
		if err != nil {
			return nil, err
		}
		out := make([]Value, len(items))
		for i, it := range items {
			if out[i], err = call1(ctx, f, it); err != nil {
				return nil, err
			}
		}
		return NewList(out...), nil
	})
	in.def("pmap", func(ctx context.Context, args []Value, kw *Dict) (Value, error) {
		// parallel map: pmap(xs, f, limit=4) runs at most limit calls at once
		xs, f, err := fnFirst(args)
		if err != nil {
			return nil, fmt.Errorf("pmap(): %v", err)
		}
		items, err := iterate(xs)
		if err != nil {
			return nil, err
		}
		limit, _ := kwArg(kw, "limit", int64(0)).(int64)
		out, err := pmap(ctx, items, f, int(limit))
		if err != nil {
			return nil, err
		}
		return NewList(out...), nil
	})
	in.def("await", func(ctx context.Context, args []Value, kw *Dict) (Value, error) {
		// await(x, timeout=secs): x is a future, or a list/dict containing futures
		if err := nargs("await", args, 1, 1); err != nil {
			return nil, err
		}
		var timeout time.Duration
		if t := kwArg(kw, "timeout", nil); t != nil {
			secs, ok := toFloat(t)
			if !ok {
				return nil, fmt.Errorf("await(): timeout must be a number of seconds")
			}
			timeout = time.Duration(secs * float64(time.Second))
		}
		return await(ctx, args[0], timeout)
	})
	in.def("race", func(ctx context.Context, args []Value, kw *Dict) (Value, error) {
		_, fs, err := in.tasks(ctx, "race", args)
		if err != nil {
			return nil, err
		}
		return race(ctx, fs)
	})
	in.def("as_completed", func(ctx context.Context, args []Value, kw *Dict) (Value, error) {
		keys, fs, err := in.tasks(ctx, "as_completed", args)
		if err != nil {
			return nil, err
		}
		return asCompleted(keys, fs), nil
	})
	in.def("filter", func(ctx context.Context, args []Value, kw *Dict) (Value, error) {
		xs, f, err := fnFirst(args)
		if err != nil {
			return nil, fmt.Errorf("filter(): %v", err)
		}
		items, err := iterate(xs)
		if err != nil {
			return nil, err
		}
		var out []Value
		for _, it := range items {
			ok, err := call1(ctx, f, it)
			if err != nil {
				return nil, err
			}
			if truthy(ok) {
				out = append(out, it)
			}
		}
		return NewList(out...), nil
	})
	in.def("reduce", func(ctx context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("reduce", args, 2, 3); err != nil {
			return nil, err
		}
		xs, f, err := fnFirst(args[:2])
		if err != nil {
			return nil, fmt.Errorf("reduce(): %v", err)
		}
		items, err := iterate(xs)
		if err != nil {
			return nil, err
		}
		var acc Value
		if len(args) == 3 {
			acc = args[2]
		} else {
			if len(items) == 0 {
				return nil, fmt.Errorf("reduce() of empty sequence with no initial value")
			}
			acc, items = items[0], items[1:]
		}
		for _, it := range items {
			if acc, err = f.Call(ctx, []Value{acc, it}, nil); err != nil {
				return nil, err
			}
		}
		return acc, nil
	})
	in.def("sum", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("sum", args, 1, 2); err != nil {
			return nil, err
		}
		items, err := iterate(args[0])
		if err != nil {
			return nil, err
		}
		var acc Value = int64(0)
		if len(args) == 2 {
			acc = args[1]
		}
		for _, it := range items {
			if acc, err = binop("+", acc, it); err != nil {
				return nil, err
			}
		}
		return acc, nil
	})
	minmax := func(name string, want int) func(context.Context, []Value, *Dict) (Value, error) {
		return func(ctx context.Context, args []Value, kw *Dict) (Value, error) {
			items := args
			if len(args) == 1 {
				var err error
				if items, err = iterate(args[0]); err != nil {
					return nil, err
				}
			}
			if len(items) == 0 {
				return nil, fmt.Errorf("%s() of empty sequence", name)
			}
			key, _ := kwArg(kw, "key", nil).(Callable)
			best := items[0]
			bestKey := best
			for i, it := range items {
				k := it
				if key != nil {
					var err error
					if k, err = call1(ctx, key, it); err != nil {
						return nil, err
					}
				}
				if i == 0 {
					bestKey = k
					continue
				}
				c, err := compare(k, bestKey)
				if err != nil {
					return nil, err
				}
				if c == want {
					best, bestKey = it, k
				}
			}
			return best, nil
		}
	}
	in.def("min", minmax("min", -1))
	in.def("max", minmax("max", 1))
	in.def("sorted", func(ctx context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("sorted", args, 1, 1); err != nil {
			return nil, err
		}
		items, err := iterate(args[0])
		if err != nil {
			return nil, err
		}
		out := append([]Value(nil), items...)
		var keyFn func(Value) (Value, error)
		if k, ok := kwArg(kw, "key", nil).(Callable); ok {
			keyFn = func(v Value) (Value, error) { return call1(ctx, k, v) }
		}
		if err := sortValues(out, keyFn); err != nil {
			return nil, err
		}
		if truthy(kwArg(kw, "reverse", false)) {
			reverse(out)
		}
		return NewList(out...), nil
	})
	in.def("reversed", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("reversed", args, 1, 1); err != nil {
			return nil, err
		}
		if s, ok := args[0].(string); ok {
			rs := []rune(s)
			for i, j := 0, len(rs)-1; i < j; i, j = i+1, j-1 {
				rs[i], rs[j] = rs[j], rs[i]
			}
			return string(rs), nil
		}
		items, err := iterate(args[0])
		if err != nil {
			return nil, err
		}
		out := append([]Value(nil), items...)
		reverse(out)
		return NewList(out...), nil
	})
	in.def("enumerate", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("enumerate", args, 1, 1); err != nil {
			return nil, err
		}
		items, err := iterate(args[0])
		if err != nil {
			return nil, err
		}
		start, _ := kwArg(kw, "start", int64(0)).(int64)
		out := make([]Value, len(items))
		for i, it := range items {
			out[i] = NewList(start+int64(i), it)
		}
		return NewList(out...), nil
	})
	in.def("zip", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		var lists [][]Value
		n := -1
		for _, a := range args {
			items, err := iterate(a)
			if err != nil {
				return nil, err
			}
			lists = append(lists, items)
			if n < 0 || len(items) < n {
				n = len(items)
			}
		}
		out := make([]Value, max(n, 0))
		for i := range out {
			row := make([]Value, len(lists))
			for j, l := range lists {
				row[j] = l[i]
			}
			out[i] = NewList(row...)
		}
		return NewList(out...), nil
	})
	in.def("any", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("any", args, 1, 1); err != nil {
			return nil, err
		}
		items, err := iterate(args[0])
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			if truthy(it) {
				return true, nil
			}
		}
		return false, nil
	})
	in.def("all", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("all", args, 1, 1); err != nil {
			return nil, err
		}
		items, err := iterate(args[0])
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			if !truthy(it) {
				return false, nil
			}
		}
		return true, nil
	})
	in.def("flatten", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("flatten", args, 1, 1); err != nil {
			return nil, err
		}
		items, err := iterate(args[0])
		if err != nil {
			return nil, err
		}
		var out []Value
		for _, it := range items {
			if l, ok := it.(*List); ok {
				out = append(out, l.Elems...)
			} else {
				out = append(out, it)
			}
		}
		return NewList(out...), nil
	})
	in.def("join", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("join", args, 1, 2); err != nil {
			return nil, err
		}
		sep := ""
		if len(args) == 2 {
			sep = Str(args[1])
		}
		items, err := iterate(args[0])
		if err != nil {
			return nil, err
		}
		parts := make([]string, len(items))
		for i, it := range items {
			parts[i] = Str(it)
		}
		return strings.Join(parts, sep), nil
	})
	in.def("split", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("split", args, 1, 2); err != nil {
			return nil, err
		}
		return strSplit(Str(args[0]), args[1:])
	})
	in.def("keys", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		d, err := oneDict("keys", args)
		if err != nil {
			return nil, err
		}
		return dictKeys(d), nil
	})
	in.def("values", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		d, err := oneDict("values", args)
		if err != nil {
			return nil, err
		}
		return dictValues(d), nil
	})
	in.def("items", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		d, err := oneDict("items", args)
		if err != nil {
			return nil, err
		}
		return dictItems(d), nil
	})
	in.def("get", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("get", args, 2, 3); err != nil {
			return nil, err
		}
		var def Value
		if len(args) == 3 {
			def = args[2]
		}
		switch c := args[0].(type) {
		case *Dict:
			k, err := dictKey(args[1])
			if err != nil {
				return nil, err
			}
			if v, ok := c.m[k]; ok {
				return v, nil
			}
			return def, nil
		case *List:
			if v, err := index(c, args[1]); err == nil {
				return v, nil
			}
			return def, nil
		}
		return nil, fmt.Errorf("get() expects a dict or list")
	})
	in.def("abs", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("abs", args, 1, 1); err != nil {
			return nil, err
		}
		switch n := args[0].(type) {
		case int64:
			if n < 0 {
				return -n, nil
			}
			return n, nil
		case float64:
			return math.Abs(n), nil
		}
		return nil, fmt.Errorf("abs() expects a number")
	})
	in.def("round", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("round", args, 1, 2); err != nil {
			return nil, err
		}
		f, ok := toFloat(args[0])
		if !ok {
			return nil, fmt.Errorf("round() expects a number")
		}
		if len(args) == 1 {
			return int64(math.RoundToEven(f)), nil
		}
		nd, _ := args[1].(int64)
		p := math.Pow(10, float64(nd))
		return math.Round(f*p) / p, nil
	})
	in.def("partial", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if len(args) == 0 {
			return nil, fmt.Errorf("partial() expects a function")
		}
		f, ok := args[0].(Callable)
		if !ok {
			return nil, fmt.Errorf("partial(): %s is not callable", typeName(args[0]))
		}
		bound := append([]Value(nil), args[1:]...)
		return &Builtin{Name: "partial", Fn: func(ctx context.Context, more []Value, kw2 *Dict) (Value, error) {
			k := kw
			if kw2 != nil {
				if k == nil {
					k = kw2
				} else {
					k = k.copy()
					for _, key := range kw2.keys {
						k.set(key, kw2.m[key])
					}
				}
			}
			return f.Call(ctx, append(append([]Value(nil), bound...), more...), k)
		}}, nil
	})
	in.def("json", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("json", args, 1, 1); err != nil {
			return nil, err
		}
		return orderedJSON(args[0], truthy(kwArg(kw, "indent", false)))
	})
	in.def("parse_json", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("parse_json", args, 1, 1); err != nil {
			return nil, err
		}
		s := strings.TrimSpace(Str(args[0]))
		// tolerate ```json fences in model output
		if strings.HasPrefix(s, "```") {
			s = strings.TrimPrefix(s, "```json")
			s = strings.TrimPrefix(s, "```")
			s = strings.TrimSuffix(strings.TrimSpace(s), "```")
		}
		v, err := ParseJSON(s)
		if err != nil {
			return nil, fmt.Errorf("parse_json: %v", err)
		}
		return v, nil
	})
	in.def("read", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("read", args, 1, 1); err != nil {
			return nil, err
		}
		b, err := os.ReadFile(Str(args[0]))
		if err != nil {
			return nil, err
		}
		return string(b), nil
	})
	in.def("write", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("write", args, 2, 2); err != nil {
			return nil, err
		}
		return nil, os.WriteFile(Str(args[0]), []byte(Str(args[1])), 0o644)
	})
	in.def("env", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("env", args, 1, 2); err != nil {
			return nil, err
		}
		if v, ok := os.LookupEnv(Str(args[0])); ok {
			return v, nil
		}
		if len(args) == 2 {
			return args[1], nil
		}
		return nil, nil
	})
	in.def("now", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		layout := time.RFC3339
		if len(args) == 1 {
			layout = Str(args[0])
		}
		return time.Now().Format(layout), nil
	})
	in.def("sleep", func(ctx context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("sleep", args, 1, 1); err != nil {
			return nil, err
		}
		f, _ := toFloat(args[0])
		select {
		case <-time.After(time.Duration(f * float64(time.Second))):
			return nil, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	stdin := bufio.NewReader(os.Stdin)
	in.def("input", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if len(args) > 0 {
			fmt.Fprint(in.Out, Str(args[0]))
		}
		line, err := stdin.ReadString('\n')
		if err != nil && line == "" {
			return nil, err
		}
		return strings.TrimRight(line, "\r\n"), nil
	})
	in.def("error", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		parts := make([]string, len(args))
		for i, a := range args {
			parts[i] = Str(a)
		}
		return nil, errors.New(strings.Join(parts, " "))
	})
	in.def("assert", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("assert", args, 1, 2); err != nil {
			return nil, err
		}
		if !truthy(args[0]) {
			msg := "assertion failed"
			if len(args) == 2 {
				msg += ": " + Str(args[1])
			}
			return nil, errors.New(msg)
		}
		return nil, nil
	})
	in.def("try", func(ctx context.Context, args []Value, kw *Dict) (Value, error) {
		// try(f, fallback): calls f(); on error returns fallback, or
		// fallback(message) when fallback is a function.
		if err := nargs("try", args, 1, 2); err != nil {
			return nil, err
		}
		f, ok := args[0].(Callable)
		if !ok {
			return nil, fmt.Errorf("try() expects a function")
		}
		v, err := f.Call(ctx, nil, nil)
		if err == nil {
			return v, nil
		}
		var exit *ExitError
		if ctx.Err() != nil || errors.As(err, &exit) {
			return nil, err
		}
		if len(args) == 1 {
			return nil, nil
		}
		if h, ok := args[1].(Callable); ok {
			return h.Call(ctx, []Value{Message(err)}, nil)
		}
		return args[1], nil
	})
	in.def("exit", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		// exit(code=0): leaves the REPL, or ends a script with that status
		if err := nargs("exit", args, 0, 1); err != nil {
			return nil, err
		}
		code := kwArg(kw, "code", int64(0))
		if len(args) == 1 {
			code = args[0]
		}
		n, ok := code.(int64)
		if !ok {
			return nil, fmt.Errorf("exit() expects an integer status, got %s", typeName(code))
		}
		return nil, &ExitError{Code: int(n)}
	})
	in.def("load", func(ctx context.Context, args []Value, kw *Dict) (Value, error) {
		if err := nargs("load", args, 1, 1); err != nil {
			return nil, err
		}
		b, err := os.ReadFile(Str(args[0]))
		if err != nil {
			return nil, err
		}
		_, err = in.Eval(ctx, string(b))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", Str(args[0]), err)
		}
		return nil, nil
	})

	// ---- agentic builtins ----

	in.def("tool", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		// @tool, @tool("description"), or tool(fn, name=..., description=...)
		name, _ := kwArg(kw, "name", "").(string)
		desc, _ := kwArg(kw, "description", "").(string)
		mk := func(v Value) (Value, error) {
			fn, ok := v.(*Function)
			if !ok {
				return nil, fmt.Errorf("tool() expects a function, got %s", typeName(v))
			}
			return toolFromFunction(fn, name, desc), nil
		}
		if len(args) == 1 {
			if s, ok := args[0].(string); ok {
				desc = s
				return &Builtin{Name: "tool", Fn: func(_ context.Context, a []Value, _ *Dict) (Value, error) {
					if err := nargs("tool", a, 1, 1); err != nil {
						return nil, err
					}
					return mk(a[0])
				}}, nil
			}
			return mk(args[0])
		}
		if len(args) == 0 {
			return &Builtin{Name: "tool", Fn: func(_ context.Context, a []Value, _ *Dict) (Value, error) {
				if err := nargs("tool", a, 1, 1); err != nil {
					return nil, err
				}
				return mk(a[0])
			}}, nil
		}
		return nil, fmt.Errorf("tool() takes a function or a description")
	})
	in.def("agent", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		cfg, err := config("agent", args, kw)
		if err != nil {
			return nil, err
		}
		return in.newAgent(cfg, nil)
	})
	in.def("swarm", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		cfg, err := config("swarm", args, kw)
		if err != nil {
			return nil, err
		}
		return in.newSwarm(cfg)
	})
	mkSwarm := func(mode string) func(context.Context, []Value, *Dict) (Value, error) {
		return func(_ context.Context, args []Value, kw *Dict) (Value, error) {
			d := NewDict()
			d.set("mode", mode)
			d.set("agents", NewList(args...))
			if kw != nil {
				for _, k := range kw.keys {
					d.set(k, kw.m[k])
				}
			}
			return in.newSwarm(d)
		}
	}
	in.def("pipeline", mkSwarm("pipeline"))
	in.def("parallel", mkSwarm("parallel"))
	in.def("distribute", mkSwarm("distribute"))
	in.def("supervisor", func(ctx context.Context, args []Value, kw *Dict) (Value, error) {
		if len(args) < 2 {
			return nil, fmt.Errorf("supervisor(lead, worker, ...) needs a lead and at least one worker")
		}
		d := NewDict()
		d.set("mode", "supervisor")
		d.set("lead", args[0])
		d.set("agents", NewList(args[1:]...))
		return in.newSwarm(d)
	})
	in.def("mcp", func(ctx context.Context, args []Value, kw *Dict) (Value, error) {
		cfg, err := config("mcp", args, kw)
		if err != nil {
			return nil, err
		}
		s, err := in.connectMCP(ctx, cfg)
		if err != nil {
			return nil, err
		}
		target := kwArg(cfg, "url", kwArg(cfg, "command", nil))
		fmt.Fprintf(in.Err, "mcp: connected to %s (%d tools)\n", Str(target), len(s.tools))
		return s, nil
	})
	in.Builtins.Set("bash", bashTool("", bashTimeout))
	in.def("fs", func(_ context.Context, args []Value, kw *Dict) (Value, error) {
		// fs(root=".", write=False): file tools confined to root
		return in.newFS(args, kw)
	})
	in.def("llm", func(ctx context.Context, args []Value, kw *Dict) (Value, error) {
		// one-shot completion: llm("prompt", instructions=..., model=...)
		if err := nargs("llm", args, 1, 1); err != nil {
			return nil, err
		}
		if in.LLM == nil {
			return nil, fmt.Errorf("no model provider configured")
		}
		model, _ := kwArg(kw, "model", in.Model).(string)
		system, _ := kwArg(kw, "instructions", "").(string)
		res, err := in.LLM.Run(ctx, llm.Request{Model: model, System: system, Prompt: Str(args[0]), MaxTokens: 16000, MaxTurns: 1})
		if err != nil {
			return nil, err
		}
		return res.Text, nil
	})
}

// config returns the settings for agent(), swarm() or mcp(): keyword
// arguments, a single dict, or a dict followed by keywords that override it.
func config(name string, args []Value, kw *Dict) (*Dict, error) {
	if len(args) == 0 {
		return kw, nil
	}
	d, ok := args[0].(*Dict)
	if len(args) > 1 || !ok {
		return nil, fmt.Errorf("%s() takes keyword arguments or a dict of settings", name)
	}
	if kw == nil {
		return d, nil
	}
	d = d.copy()
	for _, k := range kw.keys {
		d.set(k, kw.m[k])
	}
	return d, nil
}

func reverse(xs []Value) {
	for i, j := 0, len(xs)-1; i < j; i, j = i+1, j-1 {
		xs[i], xs[j] = xs[j], xs[i]
	}
}

func oneDict(name string, args []Value) (*Dict, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("%s() takes 1 argument", name)
	}
	d, ok := args[0].(*Dict)
	if !ok {
		return nil, fmt.Errorf("%s() expects a dict, got %s", name, typeName(args[0]))
	}
	return d, nil
}

func dictKeys(d *Dict) *List {
	out := make([]Value, len(d.keys))
	for i, k := range d.keys {
		out[i] = k
	}
	return NewList(out...)
}

func dictValues(d *Dict) *List {
	out := make([]Value, len(d.keys))
	for i, k := range d.keys {
		out[i] = d.m[k]
	}
	return NewList(out...)
}

func dictItems(d *Dict) *List {
	out := make([]Value, len(d.keys))
	for i, k := range d.keys {
		out[i] = NewList(k, d.m[k])
	}
	return NewList(out...)
}

func strSplit(s string, args []Value) (Value, error) {
	var parts []string
	if len(args) == 0 || args[0] == nil {
		parts = strings.Fields(s)
	} else {
		parts = strings.Split(s, Str(args[0]))
	}
	out := make([]Value, len(parts))
	for i, p := range parts {
		out[i] = p
	}
	return NewList(out...), nil
}

// getAttr resolves x.name for every value type.
func getAttr(v Value, name string) (Value, error) {
	switch v := v.(type) {
	case *Dict:
		if x, ok := v.m[name]; ok {
			return x, nil
		}
		if m := dictMethod(v, name); m != nil {
			return m, nil
		}
		return nil, fmt.Errorf("dict has no key or method %s", quote(name))
	case string:
		if m := strMethod(v, name); m != nil {
			return m, nil
		}
	case *List:
		if m := listMethod(v, name); m != nil {
			return m, nil
		}
	case *Function:
		switch name {
		case "name", "__name__":
			return v.Name, nil
		case "doc", "__doc__":
			return v.Doc, nil
		}
	case Attrs:
		if x, ok := v.Attr(name); ok {
			return x, nil
		}
	}
	return nil, fmt.Errorf("%s has no attribute %s", typeName(v), quote(name))
}

func method(name string, fn func(args []Value, kw *Dict) (Value, error)) *Builtin {
	return &Builtin{Name: name, Fn: func(_ context.Context, args []Value, kw *Dict) (Value, error) { return fn(args, kw) }}
}

func dictMethod(d *Dict, name string) *Builtin {
	switch name {
	case "get":
		return method("get", func(args []Value, _ *Dict) (Value, error) {
			if err := nargs("get", args, 1, 2); err != nil {
				return nil, err
			}
			k, err := dictKey(args[0])
			if err != nil {
				return nil, err
			}
			if v, ok := d.m[k]; ok {
				return v, nil
			}
			if len(args) == 2 {
				return args[1], nil
			}
			return nil, nil
		})
	case "keys":
		return method("keys", func([]Value, *Dict) (Value, error) { return dictKeys(d), nil })
	case "values":
		return method("values", func([]Value, *Dict) (Value, error) { return dictValues(d), nil })
	case "items":
		return method("items", func([]Value, *Dict) (Value, error) { return dictItems(d), nil })
	}
	return nil
}

func listMethod(l *List, name string) *Builtin {
	switch name {
	case "index":
		return method("index", func(args []Value, _ *Dict) (Value, error) {
			if err := nargs("index", args, 1, 1); err != nil {
				return nil, err
			}
			for i, e := range l.Elems {
				if equal(e, args[0]) {
					return int64(i), nil
				}
			}
			return nil, fmt.Errorf("%s is not in list", Repr(args[0]))
		})
	case "count":
		return method("count", func(args []Value, _ *Dict) (Value, error) {
			if err := nargs("count", args, 1, 1); err != nil {
				return nil, err
			}
			n := int64(0)
			for _, e := range l.Elems {
				if equal(e, args[0]) {
					n++
				}
			}
			return n, nil
		})
	}
	return nil
}

func strMethod(s, name string) *Builtin {
	str1 := func(f func(string) string) *Builtin {
		return method(name, func(args []Value, _ *Dict) (Value, error) {
			if err := nargs(name, args, 0, 0); err != nil {
				return nil, err
			}
			return f(s), nil
		})
	}
	pred := func(f func(rune) bool) *Builtin {
		return method(name, func([]Value, *Dict) (Value, error) {
			if s == "" {
				return false, nil
			}
			for _, r := range s {
				if !f(r) {
					return false, nil
				}
			}
			return true, nil
		})
	}
	strip := func(f func(string, string) string, def func(string) string) *Builtin {
		return method(name, func(args []Value, _ *Dict) (Value, error) {
			if len(args) == 1 {
				return f(s, Str(args[0])), nil
			}
			return def(s), nil
		})
	}
	switch name {
	case "upper":
		return str1(strings.ToUpper)
	case "lower":
		return str1(strings.ToLower)
	case "title":
		return str1(func(s string) string {
			prev := ' '
			return strings.Map(func(r rune) rune {
				defer func() { prev = r }()
				if unicode.IsSpace(prev) {
					return unicode.ToUpper(r)
				}
				return unicode.ToLower(r)
			}, s)
		})
	case "capitalize":
		return str1(func(s string) string {
			if s == "" {
				return s
			}
			rs := []rune(strings.ToLower(s))
			rs[0] = unicode.ToUpper(rs[0])
			return string(rs)
		})
	case "strip":
		return strip(strings.Trim, strings.TrimSpace)
	case "lstrip":
		return strip(strings.TrimLeft, func(s string) string { return strings.TrimLeftFunc(s, unicode.IsSpace) })
	case "rstrip":
		return strip(strings.TrimRight, func(s string) string { return strings.TrimRightFunc(s, unicode.IsSpace) })
	case "isdigit":
		return pred(unicode.IsDigit)
	case "isalpha":
		return pred(unicode.IsLetter)
	case "isspace":
		return pred(unicode.IsSpace)
	case "split":
		return method(name, func(args []Value, _ *Dict) (Value, error) { return strSplit(s, args) })
	case "splitlines":
		return method(name, func([]Value, *Dict) (Value, error) {
			return strSplit(strings.TrimRight(s, "\n"), []Value{"\n"})
		})
	case "join":
		return method(name, func(args []Value, _ *Dict) (Value, error) {
			if err := nargs("join", args, 1, 1); err != nil {
				return nil, err
			}
			items, err := iterate(args[0])
			if err != nil {
				return nil, err
			}
			parts := make([]string, len(items))
			for i, it := range items {
				parts[i] = Str(it)
			}
			return strings.Join(parts, s), nil
		})
	case "replace":
		return method(name, func(args []Value, _ *Dict) (Value, error) {
			if err := nargs("replace", args, 2, 2); err != nil {
				return nil, err
			}
			return strings.ReplaceAll(s, Str(args[0]), Str(args[1])), nil
		})
	case "startswith":
		return method(name, func(args []Value, _ *Dict) (Value, error) {
			if err := nargs(name, args, 1, 1); err != nil {
				return nil, err
			}
			return strings.HasPrefix(s, Str(args[0])), nil
		})
	case "endswith":
		return method(name, func(args []Value, _ *Dict) (Value, error) {
			if err := nargs(name, args, 1, 1); err != nil {
				return nil, err
			}
			return strings.HasSuffix(s, Str(args[0])), nil
		})
	case "find":
		return method(name, func(args []Value, _ *Dict) (Value, error) {
			if err := nargs(name, args, 1, 1); err != nil {
				return nil, err
			}
			i := strings.Index(s, Str(args[0]))
			if i < 0 {
				return int64(-1), nil
			}
			return int64(len([]rune(s[:i]))), nil
		})
	case "count":
		return method(name, func(args []Value, _ *Dict) (Value, error) {
			if err := nargs(name, args, 1, 1); err != nil {
				return nil, err
			}
			return int64(strings.Count(s, Str(args[0]))), nil
		})
	}
	return nil
}

type headerTransport struct {
	headers map[string]string
	base    http.RoundTripper
}

func (t *headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for k, v := range t.headers {
		r.Header.Set(k, v)
	}
	return t.base.RoundTrip(r)
}

func headerClient(headers map[string]string) *http.Client {
	return &http.Client{Transport: &headerTransport{headers: headers, base: http.DefaultTransport}}
}
