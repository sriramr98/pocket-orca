.PHONY: test lint install-cli

test:
	./host/entrypoint_test.sh
	(cd host/helper && go test -count=1 ./...)
	(cd controller && go test -count=1 ./...)
	(cd cli && go test -count=1 ./...)
	(cd app && flutter test)

lint:
	@unformatted=$$(gofmt -l host/helper controller cli); \
	if [ -n "$$unformatted" ]; then \
		echo "Unformatted Go files:"; \
		echo "$$unformatted"; \
		exit 1; \
	fi
	(cd host/helper && go vet ./...)
	(cd controller && go vet ./...)
	(cd cli && go vet ./...)
	(cd app && flutter analyze)

install-cli:
	@bin_dir="$$(go env GOBIN)"; \
	if [ -z "$$bin_dir" ]; then bin_dir="$$(go env GOPATH)/bin"; fi; \
	mkdir -p "$$bin_dir"; \
	(cd cli && go build -o "$$bin_dir/orca-host" .)
