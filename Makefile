PREFIX ?= /usr/local
BIN = $(DESTDIR)$(PREFIX)/bin
MENU = $(DESTDIR)$(PREFIX)/share/applications/throwbox.desktop
ICON = $(DESTDIR)$(PREFIX)/share/icons/hicolor/scalable/apps/throwbox.svg
VERSION = $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: build image test test-e2e dist check install uninstall clean

build:
	go build -trimpath -ldflags "-X main.version=$(VERSION)" -o throwbox .

# The base image for all boxes. Downloads Debian and starts a temporary VM.
image:
	image/build.sh

test:
	go test -timeout 60s ./...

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
	install -Dm644 desktop/throwbox.svg $(ICON)
	install -Dm644 desktop/throwbox.desktop $(MENU)
	sed -i "s#@BIN@#$(PREFIX)/bin#" $(MENU)

uninstall:
	rm -f $(BIN)/throwbox $(MENU) $(ICON)
	if [ "$$(readlink $(BIN)/tbox)" = throwbox ]; then rm $(BIN)/tbox; fi

# The files of a release, see .github/workflows/release.yml.
NAME = throwbox-$(VERSION)-linux-amd64
dist:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(MAKE) build
	mkdir -p dist
	tar --sort=name --owner=0 --group=0 --numeric-owner --mode=u+w,go=rX \
		--mtime=@$$(git log -1 --format=%ct) --transform='s,^,$(NAME)/,' -I 'gzip -n' \
		-cf dist/$(NAME).tar.gz throwbox Makefile README.md CHANGELOG.md LICENSE desktop docs
	cd dist && sha256sum $(NAME).tar.gz > SHA256SUMS

clean:
	rm -f throwbox
