PREFIX ?= /usr/local
VERSION = $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: build image test check install uninstall clean

build:
	go build -trimpath -ldflags "-X main.version=$(VERSION)" -o claudbox .

# The base image for all boxes. Downloads Debian and starts a temporary VM.
image:
	image/build.sh

test:
	go test ./...

check:
	@files=$$(gofmt -l .); test -z "$$files" || { echo "Run gofmt on: $$files"; exit 1; }
	go vet ./...
	bash -n image/build.sh
	bash -n image/provision.sh
	@if command -v shellcheck >/dev/null; then shellcheck image/*.sh; else echo 'shellcheck is not installed, skipped'; fi

# Only copies. Run "make" as a normal user first, so nothing is built as root.
install:
	@test -x claudbox || { echo 'Run "make" first, without sudo.'; exit 1; }
	install -Dm755 claudbox $(DESTDIR)$(PREFIX)/bin/claudbox

uninstall:
	rm -f $(DESTDIR)$(PREFIX)/bin/claudbox

clean:
	rm -f claudbox
