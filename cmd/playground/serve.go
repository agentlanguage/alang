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
		log.Fatalf("%s/alang.wasm not found; run make playground-build first", *dir)
	}
	mux := http.NewServeMux()
	files := http.FileServer(http.Dir(*dir))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// revalidate every time, so edits to lessons.js and app.js show
		// up on reload instead of coming from the browser's cache
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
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
