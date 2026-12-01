CONTROLLER_GEN_VERSION ?= v0.17.0
CONVERSION_GEN_VERSION ?= v0.34.0
GOBIN ?= $(shell go env GOPATH)/bin

CHECKPOINT_APIS := $(CURDIR)/api/checkpoint $(CURDIR)/api/checkpoint/v1
HEADER := $(CURDIR)/.license-header.txt

.PHONY: build vet test fmt-check tools generate generate-deepcopy generate-conversion verify-generate

build:
	go build ./...

vet:
	go vet ./...

test:
	go test ./...

fmt-check:
	@test -z "$$(gofmt -s -l .)" || { gofmt -s -l .; exit 1; }

tools:
	go install sigs.k8s.io/controller-tools/cmd/controller-gen@$(CONTROLLER_GEN_VERSION)
	go install k8s.io/code-generator/cmd/conversion-gen@$(CONVERSION_GEN_VERSION)

generate: generate-deepcopy generate-conversion

generate-deepcopy:
	for api in $(CHECKPOINT_APIS); do \
		rm -f $${api}/zz_generated.deepcopy.go; \
		$(GOBIN)/controller-gen object:headerFile=$(HEADER) paths=$${api}/ output:object:dir=$${api}; \
	done

generate-conversion:
	rm -f $(CURDIR)/api/checkpoint/v1/zz_generated.conversion.go
	$(GOBIN)/conversion-gen --go-header-file=$(HEADER) --output-file=zz_generated.conversion.go $(CURDIR)/api/checkpoint/v1/

verify-generate: generate
	git diff --exit-code -- api
