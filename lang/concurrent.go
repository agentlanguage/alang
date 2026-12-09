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
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Future is the result of `spawn expr`: the expression runs concurrently
// and `await` retrieves its value.
type Future struct {
	done   chan struct{}
	val    Value
	err    error
	cancel context.CancelFunc
}

// spawn evaluates x concurrently. The visible scope is snapshotted first so
// later rebinding (e.g. a loop variable) doesn't leak into the task.
func (in *Interp) spawn(ctx context.Context, env *Env, x Expr) *Future {
	ctx, cancel := context.WithCancel(ctx)
	f := &Future{done: make(chan struct{}), cancel: cancel}
	scope := env.snapshot(in.Builtins)
	go func() {
		defer cancel()
		defer close(f.done)
		defer func() {
			if r := recover(); r != nil {
				f.err = fmt.Errorf("spawned task panicked: %v", r)
			}
		}()
		f.val, f.err = in.eval(ctx, scope, x)
	}()
	return f
}

// snapshot flattens the scope chain (up to, not including, stop) into a
// single new scope.
func (e *Env) snapshot(stop *Env) *Env {
	out := NewEnv(stop)
	for s := e; s != nil && s != stop; s = s.parent {
		s.mu.RLock()
		for k, v := range s.vars {
			if _, shadowed := out.vars[k]; !shadowed {
				out.vars[k] = v
			}
		}
		s.mu.RUnlock()
	}
	return out
}

func (f *Future) String() string {
	select {
	case <-f.done:
		if f.err != nil {
			return "<future failed>"
		}
		return "<future done>"
	default:
		return "<future pending>"
	}
}

func (f *Future) Attr(name string) (Value, bool) {
	switch name {
	case "done":
		select {
		case <-f.done:
			return true, true
		default:
			return false, true
		}
	case "cancel":
		return &Builtin{Name: "cancel", Fn: func(context.Context, []Value, *Dict) (Value, error) {
			f.cancel()
			return nil, nil
		}}, true
	}
	return nil, false
}

func (f *Future) wait(ctx context.Context) (Value, error) {
	select {
	case <-f.done:
		return f.val, f.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// collectFutures finds the futures in v, looking inside lists and dicts.
func collectFutures(v Value, out *[]*Future) {
	switch v := v.(type) {
	case *Future:
		*out = append(*out, v)
	case *List:
		for _, e := range v.Elems {
			collectFutures(e, out)
		}
	case *Dict:
		for _, k := range v.keys {
			collectFutures(v.m[k], out)
		}
	}
}

// resolve replaces every (finished) future in v with its value.
func resolve(v Value) Value {
	switch v := v.(type) {
	case *Future:
		return v.val
	case *List:
		out := make([]Value, len(v.Elems))
		for i, e := range v.Elems {
			out[i] = resolve(e)
		}
		return NewList(out...)
	case *Dict:
		d := NewDict()
		for _, k := range v.keys {
			d.set(k, resolve(v.m[k]))
		}
		return d
	}
	return v
}

// await waits for every future in v. If one fails, the others are
// cancelled and its error is returned.
func await(ctx context.Context, v Value, timeout time.Duration) (Value, error) {
	var fs []*Future
	collectFutures(v, &fs)
	if len(fs) == 0 {
		return v, nil
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	errc := make(chan error, len(fs))
	for _, f := range fs {
		go func() {
			<-f.done
			errc <- f.err
		}()
	}
	cancelAll := func() {
		for _, f := range fs {
			f.cancel()
		}
	}
	for range fs {
		select {
		case err := <-errc:
			if err != nil {
				cancelAll()
				return nil, err
			}
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				cancelAll()
				return nil, fmt.Errorf("await timed out after %v", timeout)
			}
			return nil, ctx.Err()
		}
	}
	return resolve(v), nil
}

// tasks turns the arguments of race/as_completed into futures: futures are
// used as is, functions are spawned with no arguments. A single list or
// dict argument is unpacked; dict keys label the results.
func (in *Interp) tasks(ctx context.Context, name string, args []Value) (keys []string, fs []*Future, err error) {
	items := args
	if len(args) == 1 {
		switch a := args[0].(type) {
		case *List:
			items = a.Elems
		case *Dict:
			items = nil
			keys = a.keys
			for _, k := range a.keys {
				items = append(items, a.m[k])
			}
		}
	}
	for _, it := range items {
		switch it := it.(type) {
		case *Future:
			fs = append(fs, it)
		case Callable:
			fs = append(fs, in.spawnCall(ctx, it, nil))
		default:
			return nil, nil, fmt.Errorf("%s() expects futures or functions, got %s", name, typeName(it))
		}
	}
	return keys, fs, nil
}

// spawnCall runs f(args...) concurrently.
func (in *Interp) spawnCall(ctx context.Context, fn Callable, args []Value) *Future {
	ctx, cancel := context.WithCancel(ctx)
	f := &Future{done: make(chan struct{}), cancel: cancel}
	go func() {
		defer cancel()
		defer close(f.done)
		f.val, f.err = fn.Call(ctx, args, nil)
	}()
	return f
}

// race returns the first successful result and cancels the rest.
func race(ctx context.Context, fs []*Future) (Value, error) {
	if len(fs) == 0 {
		return nil, fmt.Errorf("race() needs at least one task")
	}
	type res struct {
		v   Value
		err error
	}
	c := make(chan res, len(fs))
	for _, f := range fs {
		go func() {
			<-f.done
			c <- res{f.val, f.err}
		}()
	}
	defer func() {
		for _, f := range fs {
			f.cancel()
		}
	}()
	var errs []error
	for range fs {
		select {
		case r := <-c:
			if r.err == nil {
				return r.v, nil
			}
			errs = append(errs, r.err)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, fmt.Errorf("all tasks failed: %w", errors.Join(errs...))
}

// Stream is a lazily consumed sequence of values, such as the results of
// as_completed. A for loop or comprehension takes values as they arrive;
// other consumers wait for the whole stream.
type Stream struct {
	mu   sync.Mutex
	next func(ctx context.Context) (Value, bool, error)
	used bool
}

func (s *Stream) String() string { return "<stream>" }

// Next returns the next value, or false at the end of the stream.
func (s *Stream) Next(ctx context.Context) (Value, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.next(ctx)
}

func (s *Stream) drain(ctx context.Context) ([]Value, error) {
	var out []Value
	for {
		v, ok, err := s.Next(ctx)
		if err != nil {
			return nil, err
		}
		if !ok {
			return out, nil
		}
		out = append(out, v)
	}
}

// asCompleted yields results in completion order. With keys, each result is
// a [key, value] pair. A failure cancels the remaining tasks.
func asCompleted(keys []string, fs []*Future) *Stream {
	c := make(chan int, len(fs))
	for i, f := range fs {
		go func() {
			<-f.done
			c <- i
		}()
	}
	left := len(fs)
	return &Stream{next: func(ctx context.Context) (Value, bool, error) {
		if left == 0 {
			return nil, false, nil
		}
		select {
		case i := <-c:
			left--
			f := fs[i]
			if f.err != nil {
				left = 0
				for _, g := range fs {
					g.cancel()
				}
				return nil, false, f.err
			}
			if keys != nil {
				return NewList(keys[i], f.val), true, nil
			}
			return f.val, true, nil
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
	}}
}

// forEach calls fn for each element of v, consuming streams lazily.
func forEach(ctx context.Context, v Value, fn func(Value) error) error {
	if s, ok := v.(*Stream); ok {
		for {
			x, ok, err := s.Next(ctx)
			if err != nil {
				return err
			}
			if !ok {
				return nil
			}
			if err := fn(x); err != nil {
				return err
			}
		}
	}
	items, err := iterate(v)
	if err != nil {
		return err
	}
	for _, x := range items {
		if err := fn(x); err != nil {
			return err
		}
	}
	return nil
}

// pmap maps fn over items with at most limit calls in flight (0 means no
// limit). The first error cancels the remaining calls.
func pmap(ctx context.Context, items []Value, fn Callable, limit int) ([]Value, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if limit <= 0 || limit > len(items) {
		limit = len(items)
	}
	out := make([]Value, len(items))
	sem := make(chan struct{}, max(limit, 1))
	var wg sync.WaitGroup
	var once sync.Once
	var first error
	for i, it := range items {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			defer func() { <-sem }()
			v, err := fn.Call(ctx, []Value{it}, nil)
			if err != nil {
				once.Do(func() { first = err; cancel() })
				return
			}
			out[i] = v
		})
	}
	wg.Wait()
	if first != nil {
		return nil, first
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
