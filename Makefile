.PHONY: all build test fmt vet tidy clean check proto

# The repository holds two Go modules: the library, and the resolver plugin's
# binary (resolver/default), released at its own tags. Every target runs in
# each.
MODULES := . resolver/default

all: build

build:
	@for m in $(MODULES); do (cd $$m && go build ./... && go vet ./...) || exit 1; done

test:
	@for m in $(MODULES); do (cd $$m && go test -race ./...) || exit 1; done

fmt:
	go tool gofumpt -w . 2>/dev/null || gofmt -w .

vet:
	@for m in $(MODULES); do (cd $$m && go vet ./...) || exit 1; done

tidy:
	@for m in $(MODULES); do (cd $$m && go mod tidy) || exit 1; done

clean:
	go clean -testcache

check: vet test

# Regenerate the resolver's gRPC stubs: protoc with protoc-gen-go v1.36.11 and
# protoc-gen-go-grpc v1.6.1 on PATH.
proto:
	cd resolver && protoc -I proto \
		--go_out=. --go_opt=module=github.com/blairham/stack-fragments/resolver \
		--go-grpc_out=. --go-grpc_opt=module=github.com/blairham/stack-fragments/resolver \
		stackfragments/resolver/v1/resolver.proto
