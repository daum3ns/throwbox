PREFIX ?= /usr/local
VERSION = $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: build test check install uninstall clean

build:
	go build -trimpath -ldflags "-X main.version=$(VERSION)" -o claudbox .

test:
	go test ./...

check:
	@files=$$(gofmt -l .); test -z "$$files" || { echo "Run gofmt on: $$files"; exit 1; }
	go vet ./...

# Only copies. Run "make" as a normal user first, so nothing is built as root.
install:
	@test -x claudbox || { echo 'Run "make" first, without sudo.'; exit 1; }
	install -Dm755 claudbox $(DESTDIR)$(PREFIX)/bin/claudbox

uninstall:
	rm -f $(DESTDIR)$(PREFIX)/bin/claudbox

clean:
	rm -f claudbox
