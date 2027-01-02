.PHONY: all console server app test clean
all: server app

# the browser console, which the server needs inside it
console:
	GOOS=js GOARCH=wasm go build -trimpath -ldflags="-s -w" -o web/console/app.wasm ./cmd/console
	gzip -9 -f web/console/app.wasm
	cp "$$(go env GOROOT)/lib/wasm/wasm_exec.js" web/console/

server: console
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/mashmellow-server ./cmd/mashmellow-server

app:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/mashmellow ./cmd/mashmellow

test:
	go vet ./...
	go test -race ./...
	node --test web/import_test.mjs

clean:
	rm -rf bin web/console/app.wasm.gz web/console/wasm_exec.js
