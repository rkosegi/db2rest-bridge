# Copyright 2024 Richard Kosegi
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

REGISTRY    	?= ghcr.io/rkosegi
DOCKER      	?= docker
IMAGE_NAME  	:= $(REGISTRY)/db2rest-bridge
VERSION 		:= $(shell git describe --tags --abbrev=0 | tr -d "v")
VER_PARTS   	:= $(subst ., ,$(VERSION))
VER_MAJOR		:= $(word 1,$(VER_PARTS))
VER_MINOR   	:= $(word 2,$(VER_PARTS))
VER_PATCH   	:= $(word 3,$(VER_PARTS))
VER_NEXT_PATCH  := $(VER_MAJOR).$(VER_MINOR).$(shell echo $$(($(VER_PATCH)+1)))
BUILD_DATE  	:= $(shell date -u +'%Y-%m-%dT%H:%M:%SZ')
GIT_COMMIT  	?= $(shell git rev-parse --short HEAD)
BRANCH      	?= $(strip $(shell git rev-parse --abbrev-ref HEAD))
PKG         	:= github.com/prometheus/common
ARCH        	?= $(shell go env GOARCH)
OS          	?= $(shell uname -s | tr A-Z a-z)
LDFLAGS			= -s -w
LDFLAGS			+= -X ${PKG}/version.Version=${VERSION}
LDFLAGS			+= -X ${PKG}/version.Revision=${GIT_COMMIT}
LDFLAGS			+= -X ${PKG}/version.Branch=${BRANCH}
LDFLAGS			+= -X ${PKG}/version.BuildUser=$(shell id -u -n)@$(shell hostname)
LDFLAGS			+= -X ${PKG}/version.BuildDate=${BUILD_DATE}

.DEFAULT_GOAL := build-local
.PHONY: it build build-local

update-go-deps:
	@for m in $$(go list -mod=readonly -m -f '{{ if and (not .Indirect) (not .Main)}}{{.Path}}{{end}}' all); do \
		go get $$m; \
	done
	@go mod tidy

build:
	goreleaser release --snapshot --clean

build-local: gen
	test -d dist || mkdir dist
	go fmt ./...
	go mod tidy
	GOOS=$(OS) GOARCH=$(ARCH) CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o dist/db2rest pkg/cli/main.go

lint:
	pre-commit run --all-files

test:
	test -d .cache/cov/ut || mkdir -p .cache/cov/ut
	go test -race -cover -covermode=atomic -coverpkg=./... ./... \
            -args -test.gocoverdir="$(PWD)/.cache/cov/ut"

merge-cov:
	rm -fr .cache/cov/merged
	mkdir -p .cache/cov/merged
	go tool covdata percent -i=.cache/cov/ut,.cache/cov/it
	go tool covdata merge -i=.cache/cov/ut,.cache/cov/it -o .cache/cov/merged
	go tool covdata textfmt -i=.cache/cov/merged -o coverage.out

jsonschema-to-openapi:
	test -d .cache || mkdir .cache
	yq '.$$defs | {"components": {"schemas": . }}' schemas/config.schema.json -oyaml > .cache/openapi-config-spec.yaml
	sed -i 's#/$$defs/#/components/schemas/#g' .cache/openapi-config-spec.yaml
	yq  eval-all '. as $$item ireduce ({}; . * $$item)' -i pkg/api/openapi.yaml .cache/openapi-config-spec.yaml -oyaml
	yq 'del(.components.schemas.Config.properties.backends.patternProperties)' -i pkg/api/openapi.yaml
	yq '.components.schemas.BulkUpdateMode.description |= sub("(?m)^\\s*\\n"; "")' -i pkg/api/openapi.yaml
	yq '.components.schemas.MutateMode.description |= sub("(?m)^\\s*\\n"; "")' -i pkg/api/openapi.yaml

gen: jsonschema-to-openapi
	go generate pkg/api/api.go

prepare:
	python -m venv .venv
	.venv/bin/python -m pip install pre-commit robotframework==7.4.1 robotframework-jsonlibrary==0.5 robotframework-requests==0.9.7

clean:
	rm -fr .cache/*

it:
	rm -fr .cache/systemtests/*.log .cache/systemtests/*.err .cache/cov/it
	mkdir -p .cache/cov/it
	go build -cover -covermode=atomic  -coverpkg=./... -ldflags "$(LDFLAGS)" -o dist/db2rest-cov pkg/cli/main.go
	.venv/bin/python -m robot --outputdir .cache/systemtests systemtests/*-suite.robot

run:
	$(DOCKER) run -ti -p 22001:22001 -v $(PWD)/config.yaml:/config.yaml $(IMAGE_NAME):v$(VERSION)-$(ARCH) server --log-level debug --log-format json
