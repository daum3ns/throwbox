PREFIX ?= /usr/local
BIN = $(DESTDIR)$(PREFIX)/bin
VERSION = $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: build image test test-e2e check install uninstall clean

build:
	go build -trimpath -ldflags "-X main.version=$(VERSION)" -o throwbox .

# The base image for all boxes. Downloads Debian and starts a temporary VM.
image:
	image/build.sh

test:
	go test ./...

# Starts real VMs. Needs KVM and the base image.
test-e2e: build
	go test -count=1 -tags e2e -run E2E -v .

check:
	@files=$$(gofmt -l .); test -z "$$files" || { echo "Run gofmt on: $$files"; exit 1; }
	go vet -tags e2e ./...
	bash -n image/build.sh
	bash -n image/provision.sh
	@if command -v shellcheck >/dev/null; then shellcheck image/*.sh; else echo 'shellcheck is not installed, skipped'; fi

# Only copies. Run "make" as a normal user first, so nothing is built as root.
install:
	@test -x throwbox || { echo 'Run "make" first, without sudo.'; exit 1; }
	install -Dm755 throwbox $(BIN)/throwbox
	@# Short name, unless another program already uses it.
	test -e $(BIN)/tbox || ln -s throwbox $(BIN)/tbox

uninstall:
	rm -f $(BIN)/throwbox
	if [ "$$(readlink $(BIN)/tbox)" = throwbox ]; then rm $(BIN)/tbox; fi

clean:
	rm -f throwbox
