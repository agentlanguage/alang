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
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Value is any alang value. The concrete types are:
//
//	nil                 None
//	bool, int64, float64, string
//	*List, *Dict        immutable collections
//	*Function, *Builtin, *Tool, *Agent, *Swarm, *MCPServer  callables & objects
type Value any

// List is an immutable list.
type List struct{ Elems []Value }

// Dict is an immutable dictionary with string keys that preserves
// insertion order.
type Dict struct {
	keys []string
	m    map[string]Value
}

func NewList(elems ...Value) *List { return &List{Elems: elems} }

func NewDict() *Dict { return &Dict{m: map[string]Value{}} }

// set mutates the dict; it must only be used while building a new value.
func (d *Dict) set(k string, v Value) {
	if _, ok := d.m[k]; !ok {
		d.keys = append(d.keys, k)
	}
	d.m[k] = v
}

func (d *Dict) Get(k string) (Value, bool) { v, ok := d.m[k]; return v, ok }
func (d *Dict) Keys() []string             { return d.keys }
func (d *Dict) Len() int                   { return len(d.keys) }

func (d *Dict) copy() *Dict {
	n := &Dict{keys: append([]string(nil), d.keys...), m: make(map[string]Value, len(d.m))}
	for k, v := range d.m {
		n.m[k] = v
	}
	return n
}

// DictOf builds a dict from alternating key/value pairs.
func DictOf(kv ...any) *Dict {
	d := NewDict()
	for i := 0; i+1 < len(kv); i += 2 {
		d.set(kv[i].(string), kv[i+1])
	}
	return d
}

func typeName(v Value) string {
	switch v := v.(type) {
	case nil:
		return "None"
	case bool:
		return "bool"
	case int64:
		return "int"
	case float64:
		return "float"
	case string:
		return "str"
	case *List:
		return "list"
	case *Dict:
		return "dict"
	case *Function:
		return "function"
	case *Builtin:
		return "builtin"
	case *Tool:
		return "tool"
	case *Agent:
		return "agent"
	case *Swarm:
		return "swarm"
	case *MCPServer:
		return "mcp"
	case *Toolset:
		return "toolset"
	case *Future:
		return "future"
	case *Stream:
		return "stream"
	default:
		return fmt.Sprintf("%T", v)
	}
}

func truthy(v Value) bool {
	switch v := v.(type) {
	case nil:
		return false
	case bool:
		return v
	case int64:
		return v != 0
	case float64:
		return v != 0
	case string:
		return v != ""
	case *List:
		return len(v.Elems) > 0
	case *Dict:
		return v.Len() > 0
	}
	return true
}

// Str converts a value to its display string (Python's str()).
func Str(v Value) string {
	if s, ok := v.(string); ok {
		return s
	}
	return Repr(v)
}

// Repr converts a value to its source-like representation.
func Repr(v Value) string {
	var b strings.Builder
	writeRepr(&b, v)
	return b.String()
}

func writeRepr(b *strings.Builder, v Value) {
	switch v := v.(type) {
	case nil:
		b.WriteString("None")
	case bool:
		if v {
			b.WriteString("True")
		} else {
			b.WriteString("False")
		}
	case int64:
		b.WriteString(strconv.FormatInt(v, 10))
	case float64:
		b.WriteString(formatFloat(v))
	case string:
		b.WriteString(quote(v))
	case *List:
		b.WriteByte('[')
		for i, e := range v.Elems {
			if i > 0 {
				b.WriteString(", ")
			}
			writeRepr(b, e)
		}
		b.WriteByte(']')
	case *Dict:
		b.WriteByte('{')
		for i, k := range v.keys {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(quote(k))
			b.WriteString(": ")
			writeRepr(b, v.m[k])
		}
		b.WriteByte('}')
	case fmt.Stringer:
		b.WriteString(v.String())
	default:
		fmt.Fprintf(b, "<%s>", typeName(v))
	}
}

func quote(s string) string {
	q := strconv.Quote(s)
	if strings.Contains(s, `"`) && !strings.Contains(s, "'") {
		inner := strings.ReplaceAll(q[1:len(q)-1], `\"`, `"`)
		return "'" + inner + "'"
	}
	return q
}

func formatFloat(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	case math.IsNaN(f):
		return "nan"
	}
	s := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(s, ".eEn") {
		s += ".0"
	}
	return s
}

func equal(a, b Value) bool {
	switch a := a.(type) {
	case int64:
		switch b := b.(type) {
		case int64:
			return a == b
		case float64:
			return float64(a) == b
		}
		return false
	case float64:
		switch b := b.(type) {
		case int64:
			return a == float64(b)
		case float64:
			return a == b
		}
		return false
	case *List:
		bl, ok := b.(*List)
		if !ok || len(a.Elems) != len(bl.Elems) {
			return false
		}
		for i := range a.Elems {
			if !equal(a.Elems[i], bl.Elems[i]) {
				return false
			}
		}
		return true
	case *Dict:
		bd, ok := b.(*Dict)
		if !ok || a.Len() != bd.Len() {
			return false
		}
		for _, k := range a.keys {
			bv, ok := bd.m[k]
			if !ok || !equal(a.m[k], bv) {
				return false
			}
		}
		return true
	case nil, bool, string:
		return a == b
	}
	return a == b
}

func compare(a, b Value) (int, error) {
	switch a := a.(type) {
	case int64:
		switch b := b.(type) {
		case int64:
			return cmpOrdered(a, b), nil
		case float64:
			return cmpOrdered(float64(a), b), nil
		}
	case float64:
		switch b := b.(type) {
		case int64:
			return cmpOrdered(a, float64(b)), nil
		case float64:
			return cmpOrdered(a, b), nil
		}
	case string:
		if b, ok := b.(string); ok {
			return strings.Compare(a, b), nil
		}
	case *List:
		if b, ok := b.(*List); ok {
			for i := 0; i < len(a.Elems) && i < len(b.Elems); i++ {
				c, err := compare(a.Elems[i], b.Elems[i])
				if err != nil || c != 0 {
					return c, err
				}
			}
			return cmpOrdered(len(a.Elems), len(b.Elems)), nil
		}
	case bool:
		if b, ok := b.(bool); ok {
			return cmpOrdered(b2i(a), b2i(b)), nil
		}
	}
	return 0, fmt.Errorf("cannot compare %s and %s", typeName(a), typeName(b))
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func cmpOrdered[T int | int64 | float64](a, b T) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func sortValues(xs []Value, key func(Value) (Value, error)) error {
	keys := xs
	if key != nil {
		keys = make([]Value, len(xs))
		for i, x := range xs {
			k, err := key(x)
			if err != nil {
				return err
			}
			keys[i] = k
		}
	}
	idx := make([]int, len(xs))
	for i := range idx {
		idx[i] = i
	}
	var err error
	sort.SliceStable(idx, func(i, j int) bool {
		c, e := compare(keys[idx[i]], keys[idx[j]])
		if e != nil {
			err = e
		}
		return c < 0
	})
	if err != nil {
		return err
	}
	out := make([]Value, len(xs))
	for i, k := range idx {
		out[i] = xs[k]
	}
	copy(xs, out)
	return nil
}

// ToJSON converts a value to plain Go data suitable for encoding/json.
func ToJSON(v Value) any {
	switch v := v.(type) {
	case *List:
		out := make([]any, len(v.Elems))
		for i, e := range v.Elems {
			out[i] = ToJSON(e)
		}
		return out
	case *Dict:
		out := make(map[string]any, v.Len())
		for _, k := range v.keys {
			out[k] = ToJSON(v.m[k])
		}
		return out
	case nil, bool, int64, float64, string:
		return v
	default:
		return Str(v)
	}
}

// FromJSON converts decoded JSON (decoded with UseNumber or plain) into
// alang values.
func FromJSON(x any) Value {
	switch x := x.(type) {
	case nil, bool, string:
		return x
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n
		}
		f, _ := x.Float64()
		return f
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1<<53 {
			return int64(x)
		}
		return x
	case int:
		return int64(x)
	case int64:
		return x
	case []any:
		l := make([]Value, len(x))
		for i, e := range x {
			l[i] = FromJSON(e)
		}
		return NewList(l...)
	case map[string]any:
		d := NewDict()
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			d.set(k, FromJSON(x[k]))
		}
		return d
	}
	return fmt.Sprint(x)
}

// orderedJSON encodes a value preserving dict key order.
func orderedJSON(v Value, indent bool) (string, error) {
	var b strings.Builder
	if err := writeJSON(&b, v); err != nil {
		return "", err
	}
	if !indent {
		return b.String(), nil
	}
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(b.String()), "", "  "); err != nil {
		return "", err
	}
	return out.String(), nil
}

func writeJSON(b *strings.Builder, v Value) error {
	switch v := v.(type) {
	case *List:
		b.WriteByte('[')
		for i, e := range v.Elems {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeJSON(b, e); err != nil {
				return err
			}
		}
		b.WriteByte(']')
	case *Dict:
		b.WriteByte('{')
		for i, k := range v.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			kb, _ := json.Marshal(k)
			b.Write(kb)
			b.WriteByte(':')
			if err := writeJSON(b, v.m[k]); err != nil {
				return err
			}
		}
		b.WriteByte('}')
	case float64:
		if math.IsInf(v, 0) || math.IsNaN(v) {
			return fmt.Errorf("cannot encode %v as JSON", v)
		}
		bs, _ := json.Marshal(v)
		b.Write(bs)
	default:
		bs, err := json.Marshal(ToJSON(v))
		if err != nil {
			return err
		}
		b.Write(bs)
	}
	return nil
}

// ParseJSON decodes a JSON document into a Value, preserving object key
// order.
func ParseJSON(s string) (Value, error) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	v, err := decodeJSON(dec)
	if err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("unexpected data after JSON value")
	}
	return v, nil
}

func decodeJSON(dec *json.Decoder) (Value, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch tok := tok.(type) {
	case json.Delim:
		switch tok {
		case '[':
			l := NewList()
			for dec.More() {
				v, err := decodeJSON(dec)
				if err != nil {
					return nil, err
				}
				l.Elems = append(l.Elems, v)
			}
			_, err := dec.Token()
			return l, err
		case '{':
			d := NewDict()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				v, err := decodeJSON(dec)
				if err != nil {
					return nil, err
				}
				d.set(kt.(string), v)
			}
			_, err := dec.Token()
			return d, err
		}
		return nil, fmt.Errorf("unexpected %v", tok)
	default:
		return FromJSON(tok), nil
	}
}
