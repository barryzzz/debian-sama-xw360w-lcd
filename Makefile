BINARY := bin/sama-lcd

.PHONY: build test clean verify

build:
	@mkdir -p bin
	go build -trimpath -ldflags="-s -w" -o $(BINARY) ./cmd/sama-lcd

test:
	go test -v ./...

verify: build test
	node --check web_ui/app.js
	sh -n run.sh tray.sh

clean:
	rm -rf bin/
