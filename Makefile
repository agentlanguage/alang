GO ?= go

# Where `go install` puts the binary: $GOBIN, else $GOPATH/bin. Override
# with `make install BINDIR=/usr/local/bin` (must be an absolute path).
BINDIR ?= $(shell $(GO) env GOBIN)
ifeq ($(BINDIR),)
BINDIR := $(shell $(GO) env GOPATH)/bin
endif

.PHONY: all build install uninstall test vet fmt check clean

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

vet:
	$(GO) vet ./...

fmt:
	gofmt -w lang llm cmd

check: vet test

clean:
	rm -rf bin
