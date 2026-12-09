//go:build !(js && wasm)

// Built natively, playground serves the browser playground on localhost
// and hands the page the API keys from the environment, so it can use real
// models without pasting keys:
//
//	go run ./cmd/playground [-addr localhost:8080] [-dir playground]
//
// The keys are served at /env.json, only to requests addressed to
// localhost.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
)

func main() {
	addr := flag.String("addr", "localhost:8080", "address to listen on (keep it on localhost)")
	dir := flag.String("dir", "playground", "directory with the playground files")
	flag.Parse()

	if _, err := os.Stat(*dir + "/alang.wasm"); err != nil {
		log.Fatalf("%s/alang.wasm not found; run make playground first", *dir)
	}
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.Dir(*dir)))
	mux.HandleFunc("/env.json", func(w http.ResponseWriter, r *http.Request) {
		// a page on another site can reach localhost through DNS
		// rebinding, but its requests carry that site's host name
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(map[string]string{
			"anthropicKey": os.Getenv("ANTHROPIC_API_KEY"),
			"geminiKey":    os.Getenv("GEMINI_API_KEY"),
			"model":        os.Getenv("ALANG_MODEL"),
		})
	})

	for _, k := range []string{"ANTHROPIC_API_KEY", "GEMINI_API_KEY"} {
		if os.Getenv(k) != "" {
			log.Printf("using %s from the environment", k)
		}
	}
	log.Printf("serving http://%s", *addr)
	log.Fatal(http.ListenAndServe(*addr, mux))
}
