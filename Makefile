PREFIX := $(HOME)/.local

.PHONY: build install uninstall

build:
	go build -o nscli .

install:
	go build -o $(PREFIX)/bin/nscli .

uninstall:
	rm -f $(PREFIX)/bin/nscli
