PREFIX ?= $(HOME)/.local

.PHONY: build test install uninstall deploy shots

build:
	scripts/build.sh

test:
	go vet ./...
	go test ./...

install:
	PREFIX=$(PREFIX) scripts/install-local.sh

uninstall:
	rm -f $(PREFIX)/bin/nscli $(PREFIX)/bin/nstui

# make deploy HOST=my-server
deploy:
	scripts/deploy.sh $(HOST)

shots: build
	scripts/shots.py docs/screenshots
