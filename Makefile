PREFIX := $(HOME)/.local

.PHONY: build install uninstall

build:
	go build -o nscli .
	go build -o nstui ./nstui/

install:
	go build -o $(PREFIX)/bin/nscli .
	go build -o $(PREFIX)/bin/nstui ./nstui/

uninstall:
	rm -f $(PREFIX)/bin/nscli $(PREFIX)/bin/nstui
