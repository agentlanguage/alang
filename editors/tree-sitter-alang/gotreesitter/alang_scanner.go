package alang

import (
	"github.com/odvcencio/gotreesitter"
)

// External token indexes matching grammar.js externals / src/scanner.c TokenType.
const (
	tokNewline = iota
	tokIndent
	tokDedent
	tokStringStart
	tokStringContent
	tokEscapeInterpolation
	tokStringEnd
	tokCloseBracket
	tokCloseParen
	tokCloseBrace
	tokExcept
	tokCount
)

type delimiterFlags uint8

const (
	flagSingleQuote delimiterFlags = 1 << 0
	flagDoubleQuote delimiterFlags = 1 << 1
	flagRaw         delimiterFlags = 1 << 2
	flagFormat      delimiterFlags = 1 << 3
	flagTriple      delimiterFlags = 1 << 4
)

func (d delimiterFlags) isFormat() bool { return d&flagFormat != 0 }
func (d delimiterFlags) isRaw() bool    { return d&flagRaw != 0 }
func (d delimiterFlags) isTriple() bool { return d&flagTriple != 0 }

func (d delimiterFlags) endChar() rune {
	switch {
	case d&flagSingleQuote != 0:
		return '\''
	case d&flagDoubleQuote != 0:
		return '"'
	default:
		return 0
	}
}

type alangScannerState struct {
	Indents                  []uint16
	Delimiters               []delimiterFlags
	InsideInterpolatedString bool
}

// alangScanner is a pure-Go port of editors/tree-sitter-alang/src/scanner.c.
type alangScanner struct {
	syms [tokCount]gotreesitter.Symbol
}

func newAlangScanner(lang *gotreesitter.Language) *alangScanner {
	s := &alangScanner{}
	if lang != nil {
		copy(s.syms[:], lang.ExternalSymbols)
	}
	return s
}

// ExternalScannerForLanguage binds a language-specific scanner instance using
// lang.ExternalSymbols so grammars.AdaptScannerForLanguage works out-of-tree.
func (*alangScanner) ExternalScannerForLanguage(lang *gotreesitter.Language) gotreesitter.ExternalScanner {
	return newAlangScanner(lang)
}

func (*alangScanner) Create() any {
	return &alangScannerState{
		Indents: []uint16{0},
	}
}

func (*alangScanner) Destroy(any) {}

func (*alangScanner) SupportsIncrementalReuse() bool               { return true }
func (*alangScanner) UsesExternalScannerCheckpoints() bool         { return true }
func (*alangScanner) RequiresIncrementalPrefixFrontierProof() bool { return true }
func (*alangScanner) PreservesStateOnScanFailure() bool            { return true }

// Serialize writes the complete scanner state in the exact layout of src/scanner.c:291-313.
// Returning 0 signals checkpoint absence when the state cannot fit in buf.
func (*alangScanner) Serialize(payload any, buf []byte) int {
	s := payload.(*alangScannerState)
	delimCount := len(s.Delimiters)
	if delimCount > 255 {
		return 0
	}
	indentCount := 0
	if len(s.Indents) > 1 {
		indentCount = len(s.Indents) - 1
	}
	needed := 2 + delimCount + 2*indentCount
	if needed > len(buf) {
		return 0
	}

	size := 0
	if s.InsideInterpolatedString {
		buf[size] = 1
	} else {
		buf[size] = 0
	}
	size++
	buf[size] = byte(delimCount)
	size++

	for _, d := range s.Delimiters[:delimCount] {
		buf[size] = byte(d)
		size++
	}
	// Indents[0] is the root sentinel (0) and is omitted.
	for i := 1; i < len(s.Indents); i++ {
		v := s.Indents[i]
		buf[size] = byte(v)
		buf[size+1] = byte(v >> 8)
		size += 2
	}
	return size
}

// Deserialize restores scanner state from buf (src/scanner.c:315-340).
func (*alangScanner) Deserialize(payload any, buf []byte) {
	s := payload.(*alangScannerState)
	s.Delimiters = s.Delimiters[:0]
	s.Indents = append(s.Indents[:0], 0)
	s.InsideInterpolatedString = false

	if len(buf) == 0 {
		return
	}
	s.InsideInterpolatedString = buf[0] != 0
	if len(buf) < 2 {
		return
	}
	delimCount := int(buf[1])
	pos := 2
	if pos+delimCount > len(buf) {
		delimCount = len(buf) - pos
	}
	for i := 0; i < delimCount; i++ {
		s.Delimiters = append(s.Delimiters, delimiterFlags(buf[pos+i]))
	}
	pos += delimCount
	for ; pos+1 < len(buf); pos += 2 {
		v := uint16(buf[pos]) | (uint16(buf[pos+1]) << 8)
		s.Indents = append(s.Indents, v)
	}
}

func isValidSym(valid []bool, idx int) bool {
	return idx >= 0 && idx < len(valid) && valid[idx]
}

// Scan mirrors src/scanner.c:55-289.
func (sc *alangScanner) Scan(payload any, lexer *gotreesitter.ExternalLexer, validSymbols []bool) bool {
	s := payload.(*alangScannerState)
	if len(s.Indents) == 0 {
		s.Indents = append(s.Indents, 0)
	}

	errorRecoveryMode := isValidSym(validSymbols, tokStringContent) && isValidSym(validSymbols, tokIndent)
	withinBrackets := isValidSym(validSymbols, tokCloseBrace) ||
		isValidSym(validSymbols, tokCloseParen) ||
		isValidSym(validSymbols, tokCloseBracket)

	advancedOnce := false
	if isValidSym(validSymbols, tokEscapeInterpolation) && len(s.Delimiters) > 0 &&
		(lexer.Lookahead() == '{' || lexer.Lookahead() == '}') && !errorRecoveryMode {
		delim := s.Delimiters[len(s.Delimiters)-1]
		if delim.isFormat() {
			lexer.MarkEnd()
			isLeftBrace := lexer.Lookahead() == '{'
			lexer.Advance(false)
			advancedOnce = true
			if (lexer.Lookahead() == '{' && isLeftBrace) || (lexer.Lookahead() == '}' && !isLeftBrace) {
				lexer.Advance(false)
				lexer.MarkEnd()
				lexer.SetResultSymbol(sc.syms[tokEscapeInterpolation])
				return true
			}
			if isLeftBrace {
				return false
			}
		}
	}

	if isValidSym(validSymbols, tokStringContent) && len(s.Delimiters) > 0 && !errorRecoveryMode {
		delim := s.Delimiters[len(s.Delimiters)-1]
		endChar := delim.endChar()
		hasContent := advancedOnce

		for lexer.Lookahead() != 0 {
			if (advancedOnce || lexer.Lookahead() == '{' || lexer.Lookahead() == '}') && delim.isFormat() {
				if lexer.Lookahead() == '}' {
					if !advancedOnce {
						lexer.MarkEnd()
						lexer.Advance(false)
						if lexer.Lookahead() == '}' {
							lexer.SetResultSymbol(sc.syms[tokStringContent])
							return hasContent
						}
						hasContent = true
						continue
					}
				} else {
					lexer.MarkEnd()
					lexer.SetResultSymbol(sc.syms[tokStringContent])
					return hasContent
				}
			}

			if lexer.Lookahead() == '\\' {
				if delim.isRaw() {
					lexer.Advance(false)
					hasContent = true
					continue
				}
				lexer.MarkEnd()
				lexer.SetResultSymbol(sc.syms[tokStringContent])
				return hasContent
			} else if lexer.Lookahead() == endChar {
				if delim.isTriple() {
					lexer.MarkEnd()
					lexer.Advance(false)
					if lexer.Lookahead() == endChar {
						lexer.Advance(false)
						if lexer.Lookahead() == endChar {
							if hasContent {
								lexer.SetResultSymbol(sc.syms[tokStringContent])
							} else {
								lexer.Advance(false)
								lexer.MarkEnd()
								s.Delimiters = s.Delimiters[:len(s.Delimiters)-1]
								lexer.SetResultSymbol(sc.syms[tokStringEnd])
								s.InsideInterpolatedString = false
							}
							return true
						}
						hasContent = true
						continue
					}
					hasContent = true
					continue
				}

				if hasContent {
					lexer.SetResultSymbol(sc.syms[tokStringContent])
				} else {
					lexer.Advance(false)
					s.Delimiters = s.Delimiters[:len(s.Delimiters)-1]
					lexer.SetResultSymbol(sc.syms[tokStringEnd])
					s.InsideInterpolatedString = false
				}
				lexer.MarkEnd()
				return true
			} else if lexer.Lookahead() == '\n' && !delim.isTriple() {
				if hasContent {
					lexer.MarkEnd()
					lexer.SetResultSymbol(sc.syms[tokStringContent])
					return true
				}
				return false
			}

			lexer.Advance(false)
			hasContent = true
			advancedOnce = false
		}

		if hasContent {
			lexer.MarkEnd()
			lexer.SetResultSymbol(sc.syms[tokStringContent])
			return true
		}
	}

	lexer.MarkEnd()

	foundEndOfLine := false
	afterContinuation := false
	var indentLength uint16
	firstCommentIndentLength := int32(-1)

indentLoop:
	for {
		switch lexer.Lookahead() {
		case '\n':
			foundEndOfLine = true
			afterContinuation = false
			indentLength = 0
			lexer.Advance(true)
		case ' ':
			if !afterContinuation {
				indentLength += uint16(lexer.AdvanceSpaces(true))
			} else {
				lexer.AdvanceSpaces(true)
			}
		case '\r', '\f':
			if !afterContinuation {
				indentLength = 0
			}
			lexer.Advance(true)
		case '\t':
			// alang counts a tab as 4 columns (SPEC.md §2.2, lang/lexer.go:260).
			if !afterContinuation {
				indentLength += 4
			}
			lexer.Advance(true)
		case '#':
			if isValidSym(validSymbols, tokIndent) ||
				isValidSym(validSymbols, tokDedent) ||
				isValidSym(validSymbols, tokNewline) ||
				isValidSym(validSymbols, tokExcept) {
				if !foundEndOfLine {
					return false
				}
				if firstCommentIndentLength == -1 {
					firstCommentIndentLength = int32(indentLength)
				}
				for lexer.Lookahead() != 0 && lexer.Lookahead() != '\n' {
					lexer.Advance(true)
				}
				if lexer.Lookahead() == '\n' {
					lexer.Advance(true)
				}
				indentLength = 0
				afterContinuation = false
				continue
			}
			break indentLoop
		case '\\':
			lexer.Advance(true)
			if lexer.Lookahead() == '\r' {
				lexer.Advance(true)
			}
			if lexer.Lookahead() == '\n' || lexer.EOF() {
				lexer.Advance(true)
				afterContinuation = true
			} else {
				return false
			}
		case 0:
			if !lexer.EOF() {
				break indentLoop
			}
			indentLength = 0
			foundEndOfLine = true
			break indentLoop
		default:
			break indentLoop
		}
	}

	if foundEndOfLine {
		currentIndentLength := s.Indents[len(s.Indents)-1]

		if isValidSym(validSymbols, tokIndent) && indentLength > currentIndentLength {
			s.Indents = append(s.Indents, indentLength)
			lexer.SetResultSymbol(sc.syms[tokIndent])
			return true
		}

		nextLook := lexer.Lookahead()
		nextTokIsStringStart := nextLook == '"' || nextLook == '\''
		if (isValidSym(validSymbols, tokDedent) ||
			(!isValidSym(validSymbols, tokNewline) && !(isValidSym(validSymbols, tokStringStart) && nextTokIsStringStart) && !withinBrackets)) &&
			indentLength < currentIndentLength &&
			!s.InsideInterpolatedString &&
			firstCommentIndentLength < int32(currentIndentLength) {
			s.Indents = s.Indents[:len(s.Indents)-1]
			lexer.SetResultSymbol(sc.syms[tokDedent])
			return true
		}

		if isValidSym(validSymbols, tokNewline) && !errorRecoveryMode {
			lexer.SetResultSymbol(sc.syms[tokNewline])
			return true
		}
	}

	if firstCommentIndentLength == -1 && isValidSym(validSymbols, tokStringStart) {
		var delim delimiterFlags
		hasFlags := false

		switch lexer.Lookahead() {
		case 'f', 'F':
			delim |= flagFormat
			hasFlags = true
			lexer.Advance(false)
		case 'r', 'R':
			delim |= flagRaw
			hasFlags = true
			lexer.Advance(false)
		}

		switch lexer.Lookahead() {
		case '\'':
			delim |= flagSingleQuote
			lexer.Advance(false)
			lexer.MarkEnd()
			if lexer.Lookahead() == '\'' {
				lexer.Advance(false)
				if lexer.Lookahead() == '\'' {
					lexer.Advance(false)
					lexer.MarkEnd()
					delim |= flagTriple
				}
			}
		case '"':
			delim |= flagDoubleQuote
			lexer.Advance(false)
			lexer.MarkEnd()
			if lexer.Lookahead() == '"' {
				lexer.Advance(false)
				if lexer.Lookahead() == '"' {
					lexer.Advance(false)
					lexer.MarkEnd()
					delim |= flagTriple
				}
			}
		}

		if delim.endChar() != 0 {
			s.Delimiters = append(s.Delimiters, delim)
			lexer.SetResultSymbol(sc.syms[tokStringStart])
			s.InsideInterpolatedString = delim.isFormat()
			return true
		}
		if hasFlags {
			return false
		}
	}

	return false
}
