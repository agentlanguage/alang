// Package alang provides a self-hosted pure-Go gotreesitter language loader
// and queries for the alang programming language.
package alang

import (
	_ "embed"
	"sync"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

//go:embed grammar_blobs/alang.bin
var alangBlob []byte

//go:embed queries/highlights.scm
var highlightQuery string

//go:embed queries/locals.scm
var localsQuery string

//go:embed queries/tags.scm
var tagsQuery string

var (
	langOnce sync.Once
	langInst *gotreesitter.Language
	langErr  error
)

// Language decodes the embedded alang grammar blob once and attaches the
// pure-Go external scanner.
func Language() (*gotreesitter.Language, error) {
	langOnce.Do(func() {
		lang, err := gotreesitter.LoadLanguage(alangBlob)
		if err != nil {
			langErr = err
			return
		}
		scanner := newAlangScanner(lang)
		lang.ExternalScanner = scanner
		grammars.RegisterExternalScanner("alang", scanner)
		grammars.RegisterExternalLexStates("alang", lang.ExternalLexStates)
		langInst = lang
	})
	return langInst, langErr
}

// HighlightQuery returns the tree-sitter highlight query for alang.
func HighlightQuery() string { return highlightQuery }

// LocalsQuery returns the tree-sitter locals query for alang.
func LocalsQuery() string { return localsQuery }

// TagsQuery returns the tree-sitter tags query for alang.
func TagsQuery() string { return tagsQuery }

func init() {
	grammars.RegisterExternalScanner("alang", &alangScanner{})
	grammars.RegisterExtension(grammars.ExtensionEntry{
		Name:             "alang",
		Extensions:       []string{".al"},
		Aliases:          []string{"al", "alang"},
		GenerateLanguage: Language,
		GrammarSource:    grammars.GrammarSourceGrammargenBlob,
		HighlightQuery:   highlightQuery,
		TagsQuery:        tagsQuery,
	})
}
