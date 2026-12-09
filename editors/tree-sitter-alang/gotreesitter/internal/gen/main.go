// Command gen compiles ../../src/grammar.json into grammar_blobs/alang.bin
// and syncs embedded query files from ../../queries/.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammargen"
)

func main() {
	grammarPath := flag.String("json", filepath.Join("..", "src", "grammar.json"), "path to tree-sitter grammar.json")
	outPath := flag.String("out", filepath.Join("grammar_blobs", "alang.bin"), "output path for compiled grammar blob")
	queriesDir := flag.String("queries", filepath.Join("..", "queries"), "source queries directory")
	flag.Parse()

	data, err := os.ReadFile(*grammarPath)
	if err != nil {
		log.Fatalf("read grammar.json: %v", err)
	}

	g, err := grammargen.ImportGrammarJSON(data)
	if err != nil {
		log.Fatalf("import grammar.json: %v", err)
	}
	g.TableBuilder = grammargen.TableBuilderTreeSitter

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	lang, err := grammargen.GenerateLanguageWithContext(ctx, g)
	if err != nil {
		log.Fatalf("generate language: %v", err)
	}

	blob, err := gotreesitter.EncodeLanguageBlob(lang)
	if err != nil {
		log.Fatalf("encode language blob: %v", err)
	}

	if err := os.MkdirAll(filepath.Dir(*outPath), 0o755); err != nil {
		log.Fatalf("mkdir %s: %v", filepath.Dir(*outPath), err)
	}
	if err := os.WriteFile(*outPath, blob, 0o644); err != nil {
		log.Fatalf("write blob: %v", err)
	}

	if err := os.MkdirAll("queries", 0o755); err != nil {
		log.Fatalf("mkdir queries: %v", err)
	}
	for _, name := range []string{"highlights.scm", "locals.scm", "tags.scm"} {
		src, err := os.ReadFile(filepath.Join(*queriesDir, name))
		if err != nil {
			log.Fatalf("read query %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join("queries", name), src, 0o644); err != nil {
			log.Fatalf("write query %s: %v", name, err)
		}
	}

	fmt.Printf("generated %s (%d bytes, %d states, %d symbols)\n",
		*outPath, len(blob), lang.StateCount, lang.SymbolCount)
}
