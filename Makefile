GO ?= go

# Where `go install` puts the binary: $GOBIN, else $GOPATH/bin. Override
# with `make install BINDIR=/usr/local/bin` (must be an absolute path).
BINDIR ?= $(shell $(GO) env GOBIN)
ifeq ($(BINDIR),)
BINDIR := $(shell $(GO) env GOPATH)/bin
endif

.PHONY: all build install uninstall test bench vet fmt check clean playground playground-build playground-test

all: build

build:
	$(GO) build -o bin/alang ./cmd/alang

install:
	GOBIN=$(BINDIR) $(GO) install ./cmd/alang
	@echo "installed $(BINDIR)/alang"

uninstall:
	rm -f $(BINDIR)/alang

test:
	$(GO) test -race ./...

# interpreter benchmarks; agents use an instant in-process model
bench:
	$(GO) test ./lang -run '^$$' -bench . -benchmem

vet:
	$(GO) vet ./...

fmt:
	gofmt -w lang internal cmd

check: vet test

# The browser playground: the interpreter compiled to WebAssembly plus a
# static page. Serve the playground directory with any web server.
playground-build:
	GOOS=js GOARCH=wasm $(GO) build -ldflags="-s -w" -o playground/alang.wasm ./cmd/playground
	cp "$$($(GO) env GOROOT)/lib/wasm/wasm_exec.js" playground/

# serves on localhost, passing ANTHROPIC_API_KEY and GEMINI_API_KEY to the page
playground: playground-build
	$(GO) run ./cmd/playground -dir playground

# runs every lesson with the offline demo model (needs node)
playground-test: playground-build
	node playground/test.mjs

clean:
	rm -rf bin playground/alang.wasm playground/wasm_exec.js
