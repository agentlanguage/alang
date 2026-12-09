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
	"fmt"
	"strings"
)

// Templates are f-strings. Besides {expr} interpolation they support
// control blocks, which makes them useful for assembling agent context:
//
//	f"""
//	Sources:
//	{for s in sources}
//	- {s.title}: {s.url}
//	{end}
//	{if notes}Notes: {notes}{else}No notes.{end}
//	"""
//
// A control tag that sits alone on its line is removed together with the
// line, so block templates don't leave blank lines behind. Use {{ and }}
// for literal braces.

type tmplItem struct {
	kind string // "text", "expr", "for", "if", "elif", "else", "end"
	text string
}

func parseTemplate(s string) ([]TmplPart, error) {
	items, err := scanTemplate(s)
	if err != nil {
		return nil, err
	}
	parts, rest, stop, err := buildTemplate(items)
	if err != nil {
		return nil, err
	}
	if stop != "" || len(rest) > 0 {
		return nil, fmt.Errorf("unexpected {%s}", stop)
	}
	return parts, nil
}

func scanTemplate(s string) ([]tmplItem, error) {
	var items []tmplItem
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			items = append(items, tmplItem{kind: "text", text: text.String()})
			text.Reset()
		}
	}
	i := 0
	for i < len(s) {
		c := s[i]
		if c == '{' && i+1 < len(s) && s[i+1] == '{' {
			text.WriteByte('{')
			i += 2
			continue
		}
		if c == '}' && i+1 < len(s) && s[i+1] == '}' {
			text.WriteByte('}')
			i += 2
			continue
		}
		if c != '{' {
			text.WriteByte(c)
			i++
			continue
		}
		end, err := matchBrace(s, i)
		if err != nil {
			return nil, err
		}
		inner := strings.TrimSpace(s[i+1 : end])
		kind, rest := classifyTag(inner)
		next := end + 1
		if kind != "expr" {
			// Trim a control tag that is alone on its line.
			lineStart := strings.LastIndexByte(s[:i], '\n') + 1
			lineEnd := strings.IndexByte(s[next:], '\n')
			if lineEnd < 0 {
				lineEnd = len(s)
			} else {
				lineEnd += next
			}
			if isBlank(s[lineStart:i]) && isBlank(s[next:lineEnd]) {
				cur := text.String()
				text.Reset()
				text.WriteString(strings.TrimRight(cur, " \t"))
				next = lineEnd
				if next < len(s) {
					next++
				}
			}
		}
		flush()
		items = append(items, tmplItem{kind: kind, text: rest})
		i = next
	}
	flush()
	return items, nil
}

func isBlank(s string) bool { return strings.TrimLeft(s, " \t\r") == "" }

func classifyTag(inner string) (kind, rest string) {
	word, rest, _ := strings.Cut(inner, " ")
	switch word {
	case "for", "if", "elif":
		return word, strings.TrimSpace(rest)
	case "else", "end":
		if strings.TrimSpace(rest) == "" {
			return word, ""
		}
	}
	return "expr", inner
}

// matchBrace returns the index of the } matching the { at s[start],
// skipping nested braces and string literals.
func matchBrace(s string, start int) (int, error) {
	depth := 0
	for i := start; i < len(s); i++ {
		switch c := s[i]; c {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i, nil
			}
		case '"', '\'':
			j := i + 1
			for j < len(s) && s[j] != c {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			i = j
		}
	}
	return 0, fmt.Errorf("unclosed { in template")
}

// buildTemplate consumes items until an elif/else/end that it doesn't own,
// returning the parts, remaining items and the stopping tag.
func buildTemplate(items []tmplItem) ([]TmplPart, []tmplItem, string, error) {
	var parts []TmplPart
	for len(items) > 0 {
		it := items[0]
		items = items[1:]
		switch it.kind {
		case "text":
			parts = append(parts, TmplText(it.text))
		case "expr":
			x, err := parseTagExpr(it.text)
			if err != nil {
				return nil, nil, "", err
			}
			parts = append(parts, TmplExpr{X: x})
		case "for":
			vars, iterSrc, ok := strings.Cut(it.text, " in ")
			if !ok {
				return nil, nil, "", fmt.Errorf("bad {for %s}: expected `for x in xs`", it.text)
			}
			var names []string
			for _, v := range strings.Split(vars, ",") {
				names = append(names, strings.TrimSpace(v))
			}
			iter, err := parseTagExpr(iterSrc)
			if err != nil {
				return nil, nil, "", err
			}
			body, rest, stop, err := buildTemplate(items)
			if err != nil {
				return nil, nil, "", err
			}
			if stop != "end" {
				return nil, nil, "", fmt.Errorf("{for} without {end}")
			}
			items = rest
			parts = append(parts, TmplFor{Vars: names, Iter: iter, Body: body})
		case "if":
			node := TmplIf{}
			cond := it.text
			for {
				c, err := parseTagExpr(cond)
				if err != nil {
					return nil, nil, "", err
				}
				node.Conds = append(node.Conds, c)
				body, rest, stop, err := buildTemplate(items)
				if err != nil {
					return nil, nil, "", err
				}
				node.Bodies = append(node.Bodies, body)
				items = rest
				if stop == "elif" {
					cond = items[0].text
					items = items[1:]
					continue
				}
				if stop == "else" {
					items = items[1:]
					body, rest, stop, err = buildTemplate(items)
					if err != nil {
						return nil, nil, "", err
					}
					node.Bodies = append(node.Bodies, body)
					items = rest
				}
				if stop != "end" {
					return nil, nil, "", fmt.Errorf("{if} without {end}")
				}
				break
			}
			parts = append(parts, node)
		case "end":
			return parts, items, "end", nil
		case "elif", "else":
			// leave the tag for the enclosing {if} to consume
			return parts, append([]tmplItem{it}, items...), it.kind, nil
		}
	}
	return parts, nil, "", nil
}

func parseTagExpr(src string) (Expr, error) {
	if strings.HasSuffix(src, "!r") {
		x, err := ParseExpr(strings.TrimSuffix(src, "!r"))
		if err != nil {
			return nil, err
		}
		return &Call{Fn: &Ident{Name: "repr"}, Args: []Arg{{Value: x}}}, nil
	}
	return ParseExpr(src)
}
