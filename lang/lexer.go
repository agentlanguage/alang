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
	"unicode"
)

type TokenKind int

const (
	EOF TokenKind = iota
	NEWLINE
	INDENT
	DEDENT
	NAME
	INT
	FLOAT
	STRING
	FSTRING
	OP
)

func (k TokenKind) String() string {
	return [...]string{"EOF", "NEWLINE", "INDENT", "DEDENT", "NAME", "INT", "FLOAT", "STRING", "FSTRING", "OP"}[k]
}

type Pos struct{ Line, Col int }

func (p Pos) String() string { return fmt.Sprintf("%d:%d", p.Line, p.Col) }

type Token struct {
	Kind TokenKind
	Text string // identifier, operator, number text, or decoded string contents
	Pos  Pos
}

func (t Token) String() string {
	switch t.Kind {
	case EOF, NEWLINE, INDENT, DEDENT:
		return t.Kind.String()
	case STRING, FSTRING:
		return fmt.Sprintf("%q", t.Text)
	}
	return fmt.Sprintf("%q", t.Text)
}

// Error is a positioned syntax or runtime error.
type Error struct {
	Pos Pos
	Msg string
	Err error // underlying error, if any
}

func (e *Error) Unwrap() error { return e.Err }

func wrapErr(p Pos, err error) *Error { return &Error{Pos: p, Msg: err.Error(), Err: err} }

// Message returns err's message without position prefixes.
func Message(err error) string {
	for {
		e, ok := err.(*Error)
		if !ok {
			return err.Error()
		}
		if e.Err == nil {
			return e.Msg
		}
		err = e.Err
	}
}

func (e *Error) Error() string {
	if e.Pos.Line == 0 {
		return e.Msg
	}
	return fmt.Sprintf("line %s: %s", e.Pos, e.Msg)
}

func errorf(p Pos, format string, args ...any) *Error {
	return &Error{Pos: p, Msg: fmt.Sprintf(format, args...)}
}

// ops are matched longest first.
var ops = []string{
	"**", "//", "==", "!=", "<=", ">=", "|>", "->",
	"+", "-", "*", "/", "%", "<", ">", "=", "(", ")", "[", "]", "{", "}",
	",", ":", ".", "@", "|",
}

type lexer struct {
	src    []rune
	i      int
	line   int
	col    int
	toks   []Token
	indent []int
	depth  int // bracket nesting; newlines are ignored inside brackets
}

// Lex converts source into tokens, synthesizing NEWLINE/INDENT/DEDENT
// tokens the way Python does.
func Lex(src string) ([]Token, error) {
	l := &lexer{src: []rune(src), line: 1, col: 1, indent: []int{0}}
	if err := l.run(); err != nil {
		return nil, err
	}
	return l.toks, nil
}

func (l *lexer) pos() Pos { return Pos{l.line, l.col} }

func (l *lexer) peek(off int) rune {
	if l.i+off < len(l.src) {
		return l.src[l.i+off]
	}
	return 0
}

func (l *lexer) advance() rune {
	r := l.src[l.i]
	l.i++
	if r == '\n' {
		l.line++
		l.col = 1
	} else {
		l.col++
	}
	return r
}

func (l *lexer) emit(k TokenKind, text string, p Pos) {
	l.toks = append(l.toks, Token{Kind: k, Text: text, Pos: p})
}

func (l *lexer) lastKind() TokenKind {
	if len(l.toks) == 0 {
		return NEWLINE
	}
	return l.toks[len(l.toks)-1].Kind
}

func (l *lexer) run() error {
	atLineStart := true
	for {
		if atLineStart && l.depth == 0 {
			if err := l.handleIndent(); err != nil {
				return err
			}
			atLineStart = false
		}
		if l.i >= len(l.src) {
			break
		}
		r := l.peek(0)
		switch {
		case r == '\n':
			p := l.pos()
			l.advance()
			if l.depth == 0 {
				if k := l.lastKind(); k != NEWLINE && k != INDENT && k != DEDENT {
					l.emit(NEWLINE, "", p)
				}
				atLineStart = true
			}
		case r == ' ' || r == '\t' || r == '\r':
			l.advance()
		case r == '\\' && l.peek(1) == '\n':
			l.advance()
			l.advance()
		case r == '#':
			for l.i < len(l.src) && l.peek(0) != '\n' {
				l.advance()
			}
		case isIdentStart(r):
			if (r == 'f' || r == 'F' || r == 'r' || r == 'R') && (l.peek(1) == '"' || l.peek(1) == '\'') {
				p := l.pos()
				l.advance()
				raw := r == 'r' || r == 'R'
				s, err := l.lexString(!raw, raw)
				if err != nil {
					return err
				}
				kind := FSTRING
				if raw {
					kind = STRING
				}
				l.emit(kind, s, p)
				continue
			}
			p := l.pos()
			start := l.i
			for l.i < len(l.src) && isIdentPart(l.peek(0)) {
				l.advance()
			}
			l.emit(NAME, string(l.src[start:l.i]), p)
		case unicode.IsDigit(r) || (r == '.' && unicode.IsDigit(l.peek(1))):
			l.lexNumber()
		case r == '"' || r == '\'':
			p := l.pos()
			s, err := l.lexString(false, false)
			if err != nil {
				return err
			}
			l.emit(STRING, s, p)
		default:
			p := l.pos()
			matched := false
			for _, op := range ops {
				if l.hasPrefix(op) {
					for range op {
						l.advance()
					}
					switch op {
					case "(", "[", "{":
						l.depth++
					case ")", "]", "}":
						if l.depth > 0 {
							l.depth--
						}
					}
					l.emit(OP, op, p)
					matched = true
					break
				}
			}
			if !matched {
				return errorf(p, "unexpected character %q", r)
			}
		}
	}
	p := l.pos()
	if k := l.lastKind(); k != NEWLINE && k != INDENT && k != DEDENT {
		l.emit(NEWLINE, "", p)
	}
	for len(l.indent) > 1 {
		l.indent = l.indent[:len(l.indent)-1]
		l.emit(DEDENT, "", p)
	}
	l.emit(EOF, "", p)
	return nil
}

func (l *lexer) hasPrefix(s string) bool {
	for j, r := range s {
		if l.peek(j) != r {
			return false
		}
	}
	return true
}

// handleIndent measures leading whitespace of a logical line and emits
// INDENT/DEDENT tokens. Blank and comment-only lines are skipped.
func (l *lexer) handleIndent() error {
	for {
		width := 0
		j := l.i
		for j < len(l.src) && (l.src[j] == ' ' || l.src[j] == '\t') {
			if l.src[j] == '\t' {
				width += 4
			} else {
				width++
			}
			j++
		}
		if j >= len(l.src) {
			for l.i < j {
				l.advance()
			}
			return nil
		}
		if l.src[j] == '\n' || l.src[j] == '#' || (l.src[j] == '\r' && j+1 < len(l.src) && l.src[j+1] == '\n') {
			// blank or comment line: consume through newline and retry
			for l.i < len(l.src) && l.peek(0) != '\n' {
				l.advance()
			}
			if l.i < len(l.src) {
				l.advance()
			}
			continue
		}
		for l.i < j {
			l.advance()
		}
		p := l.pos()
		cur := l.indent[len(l.indent)-1]
		switch {
		case width > cur:
			l.indent = append(l.indent, width)
			l.emit(INDENT, "", p)
		case width < cur:
			for width < l.indent[len(l.indent)-1] {
				l.indent = l.indent[:len(l.indent)-1]
				l.emit(DEDENT, "", p)
			}
			if width != l.indent[len(l.indent)-1] {
				return errorf(p, "inconsistent indentation")
			}
		}
		return nil
	}
}

func (l *lexer) lexNumber() {
	p := l.pos()
	start := l.i
	isFloat := false
	for l.i < len(l.src) {
		r := l.peek(0)
		if unicode.IsDigit(r) || r == '_' {
			l.advance()
		} else if r == '.' && !isFloat && unicode.IsDigit(l.peek(1)) {
			isFloat = true
			l.advance()
		} else if (r == 'e' || r == 'E') && (unicode.IsDigit(l.peek(1)) || ((l.peek(1) == '-' || l.peek(1) == '+') && unicode.IsDigit(l.peek(2)))) {
			isFloat = true
			l.advance()
			if l.peek(0) == '-' || l.peek(0) == '+' {
				l.advance()
			}
		} else {
			break
		}
	}
	text := strings.ReplaceAll(string(l.src[start:l.i]), "_", "")
	if isFloat {
		l.emit(FLOAT, text, p)
	} else {
		l.emit(INT, text, p)
	}
}

// lexString reads a quoted string starting at the opening quote. For
// f-strings, escapes are still decoded but braces are kept verbatim so the
// template parser can find interpolations; nested quotes inside {...} are
// allowed.
func (l *lexer) lexString(fstring, raw bool) (string, error) {
	p := l.pos()
	q := l.peek(0)
	triple := l.peek(1) == q && l.peek(2) == q
	if triple {
		l.advance()
		l.advance()
	}
	l.advance()
	var b strings.Builder
	braces := 0
	for {
		if l.i >= len(l.src) {
			return "", errorf(p, "unterminated string")
		}
		r := l.peek(0)
		if braces == 0 && r == q && (!triple || (l.peek(1) == q && l.peek(2) == q)) {
			l.advance()
			if triple {
				l.advance()
				l.advance()
			}
			break
		}
		if r == '\n' && !triple && braces == 0 {
			return "", errorf(p, "unterminated string")
		}
		if fstring {
			if r == '{' {
				if braces == 0 && l.peek(1) == '{' {
					b.WriteString("{{")
					l.advance()
					l.advance()
					continue
				}
				braces++
			} else if r == '}' && braces > 0 {
				braces--
			} else if braces > 0 && (r == '"' || r == '\'') {
				// nested string literal inside an interpolation
				start := l.i
				if _, err := l.lexString(false, false); err != nil {
					return "", err
				}
				b.WriteString(string(l.src[start:l.i]))
				continue
			}
		}
		if r == '\\' && !raw && braces == 0 {
			l.advance()
			if l.i >= len(l.src) {
				return "", errorf(p, "unterminated string")
			}
			e := l.advance()
			switch e {
			case 'n':
				b.WriteRune('\n')
			case 't':
				b.WriteRune('\t')
			case 'r':
				b.WriteRune('\r')
			case '0':
				b.WriteRune(0)
			case '\\', '\'', '"':
				b.WriteRune(e)
			case '\n':
				// line continuation
			case '{', '}':
				b.WriteRune('\\')
				b.WriteRune(e)
			default:
				b.WriteRune('\\')
				b.WriteRune(e)
			}
			continue
		}
		b.WriteRune(l.advance())
	}
	s := b.String()
	if triple {
		s = dedent(s)
	}
	return s, nil
}

// dedent normalizes triple-quoted strings so prompts can be indented with
// the surrounding code: a leading newline is dropped, the common leading
// whitespace is removed, and a trailing whitespace-only line is dropped.
func dedent(s string) string {
	s = strings.TrimPrefix(s, "\n")
	lines := strings.Split(s, "\n")
	if n := len(lines); n > 1 && strings.TrimSpace(lines[n-1]) == "" {
		lines = lines[:n-1]
	}
	common := -1
	for _, ln := range lines {
		if strings.TrimSpace(ln) == "" {
			continue
		}
		w := len(ln) - len(strings.TrimLeft(ln, " \t"))
		if common < 0 || w < common {
			common = w
		}
	}
	if common > 0 {
		for i, ln := range lines {
			if len(ln) >= common {
				lines[i] = ln[common:]
			} else {
				lines[i] = strings.TrimLeft(ln, " \t")
			}
		}
	}
	return strings.Join(lines, "\n")
}

func isIdentStart(r rune) bool { return r == '_' || unicode.IsLetter(r) }
func isIdentPart(r rune) bool  { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
