.PHONY: build test check clean

build:
	go build -o bin/ .

test:
	go test ./...

check:
	@files=$$(gofmt -l .) || exit 1; \
	if [ -n "$$files" ]; then printf 'Run gofmt on:\n%s\n' "$$files"; exit 1; fi
	go vet ./...
	$(MAKE) test build

clean:
	rm -f bin/tovi bin/tovi.exe
