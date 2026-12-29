# variables that should not be overridden by the user
VERSION = edge
SELF_DIR := $(dir $(abspath $(lastword $(MAKEFILE_LIST))))
CHART_DIR = $(SELF_DIR)charts/nginx-gateway-fabric
NGINX_CONF_DIR = internal/controller/nginx/conf
NJS_DIR = internal/controller/nginx/modules/src
RUST_MODULES_DIR = internal/controller/nginx/modules/rust
# Every Rust nginx module crate under RUST_MODULES_DIR. The rust-* targets loop over this list.
RUST_CRATES = ai-guardrails inference
KIND_CONFIG_FILE = $(SELF_DIR)config/cluster/kind-cluster.yaml
NGINX_DOCKER_BUILD_PLUS_ARGS = --secret id=nginx-repo.crt,src=$(SELF_DIR)nginx-repo.crt --secret id=nginx-repo.key,src=$(SELF_DIR)nginx-repo.key
NGINX_DOCKER_BUILD_NAP_WAF_ARGS = --build-arg INCLUDE_NAP_WAF=true
BUILD_AGENT = local

PROD_TELEMETRY_ENDPOINT = oss.edge.df.f5.com:443
# the telemetry related variables below are also configured in goreleaser.yml
TELEMETRY_REPORT_PERIOD = 24h
TELEMETRY_ENDPOINT=# if empty, NGF will report telemetry in its logs at debug level.
TELEMETRY_ENDPOINT_INSECURE = false

ENABLE_EXPERIMENTAL ?= false
ENABLE_INFERENCE_EXTENSION ?= false

# go build flags - should not be overridden by the user
GO_LINKER_FlAGS_VARS = -X main.version=${VERSION} -X main.telemetryReportPeriod=${TELEMETRY_REPORT_PERIOD} -X main.telemetryEndpoint=${TELEMETRY_ENDPOINT} -X main.telemetryEndpointInsecure=${TELEMETRY_ENDPOINT_INSECURE}
GO_LINKER_FLAGS_OPTIMIZATIONS = -s -w
GO_LINKER_FLAGS = $(GO_LINKER_FLAGS_OPTIMIZATIONS) $(GO_LINKER_FlAGS_VARS)

# tools versions
# renovate: datasource=github-tags depName=golangci/golangci-lint
GOLANGCI_LINT_VERSION = v2.16.0
# renovate: datasource=github-tags depName=gardener/gardener
LOGCHECK_VERSION = v1.156.1
# renovate: datasource=docker depName=kindest/node
KIND_K8S_VERSION = v1.37.0
# renovate: datasource=github-tags depName=norwoodj/helm-docs
HELM_DOCS_VERSION = v1.16.1
# helm unit-test download URL for helm 4
HELM_UNITTEST_INSTALL = https://github.com/helm-unittest/helm-unittest.git --verify=false
# renovate: datasource=github-tags depName=ahmetb/gen-crd-api-reference-docs
GEN_CRD_API_REFERENCE_DOCS_VERSION = v0.3.0
# renovate: datasource=go depName=sigs.k8s.io/controller-tools
CONTROLLER_TOOLS_VERSION = v0.23.0
# renovate: datasource=docker depName=f5networks/k8s-bigip-ctlr
CIS_VERSION = 2.20.5
# CRD link for F5 Container Ingress Services (CIS) used by GatewayLink.
CIS_CRDS_URL = https://raw.githubusercontent.com/F5Networks/k8s-bigip-ctlr/v$(CIS_VERSION)/docs/config_examples/customResourceDefinitions/customresourcedefinitions.yml
# renovate: datasource=docker depName=node
NODE_VERSION = 26
# renovate: datasource=docker depName=quay.io/helmpack/chart-testing
CHART_TESTING_VERSION = v3.15.0
# renovate: datasource=github-tags depName=dadav/helm-schema
HELM_SCHEMA_VERSION = 0.25.0
# renovate: datasource=docker depName=rust
RUST_VERSION = 1.100

# variables that can be overridden by the user
PREFIX ?= nginx-gateway-fabric## The name of the NGF image. For example, nginx-gateway-fabric
NGINX_PREFIX ?= $(PREFIX)/nginx## The name of the nginx image. For example: nginx-gateway-fabric/nginx
NGINX_PLUS_PREFIX ?= $(PREFIX)/nginx-plus## The name of the nginx plus image. For example: nginx-gateway-fabric/nginx-plus
BUILD_OS ?= ## The OS of the nginx image. Possible values: ubi and empty string, which defaults to Ubuntu distroless.
NGINX_SERVICE_TYPE ?= NodePort## The type of the nginx service. Possible values: NodePort, LoadBalancer, ClusterIP
IMAGE_SOURCE ?= build## Where images come from: build (loaded into the cluster) or registry (pulled).
DOCKER_REGISTRY ?= docker.io## Docker registry.
GHCR_REGISTRY ?= ghcr.io## GitHub container registry.
# Derived from IMAGE_SOURCE so the two cannot disagree: Never fails every pod
# whose image actually has to be pulled.
PULL_POLICY ?= $(if $(filter registry,$(IMAGE_SOURCE)),IfNotPresent,Never)## The pull policy of the images. Possible values: Always, IfNotPresent, Never
TAG ?= $(VERSION:v%=%)## The tag of the image. For example, 1.1.0
TARGET ?= local## The target of the build. Possible values: local and container
OUT_DIR ?= build/out## The folder where the binary will be stored
GOARCH ?= amd64## The architecture of the image and/or binary. For example: amd64 or arm64
GOOS ?= linux## The OS of the image and/or binary. For example: linux or darwin
PLUS_ENABLED ?= false
PLUS_LICENSE_FILE ?= $(SELF_DIR)license.jwt
REGISTRY_JWT_FILE ?= $(SELF_DIR)dockerconfig.jwt## Path to the JWT file for the NGINX private registry
NGINX_IMAGE_PULL_SECRET ?= nginx-plus-registry-secret## Image pull secret name for the NGINX Plus registry
NGINX_IMAGE_PULL_SERVER ?= private-registry.nginx.com## Registry the image pull secret authenticates to
# Only set when images are pulled: a secret named but absent from the
# cluster fails the install.
HELM_PULL_SECRET_PARAMETERS = $(if $(filter registry,$(IMAGE_SOURCE)),--set nginx.imagePullSecret=$(NGINX_IMAGE_PULL_SECRET) --set nginxGateway.serviceAccount.imagePullSecret=$(NGINX_IMAGE_PULL_SECRET))
PLUS_USAGE_ENDPOINT ?=## The N+ usage endpoint. For development, please set to the N1 staging endpoint.
HELM_PARAMETERS ?=## Optional extra parameters for the Helm install
# HELM_WAF_PARAMETERS = --set nginxGateway.plmStorage.url=f5-waf-seaweed-filer.nap5-helm-policy.svc.cluster.local:9333 --set nginxGateway.plmStorage.credentialsSecretName=nap5-helm-policy/f5-waf-seaweedfs-auth --set nginxGateway.plmStorage.tls.caSecretName=nap5-helm-policy/f5-waf-seaweedfs-ca-cert --set nginxGateway.plmStorage.tls.clientSSLSecretName=nap5-helm-policy/f5-waf-seaweedfs-client-cert --set nginxGateway.plmStorage.tls.insecureSkipVerify=true

# Extract the Plus source version from Dockerfile.rustmodules so the Plus Rust
# module build links against the correct NGINX.
NGINX_PLUS_SOURCE_VERSION := $(shell sed -n 's/^ARG NGINX_PLUS_SOURCE_VERSION=//p' $(SELF_DIR)build/Dockerfile.rustmodules)

RUST_MODULES_OUT_OSS  = $(SELF_DIR)build/out/rust-modules-oss
RUST_MODULES_OUT_PLUS = $(SELF_DIR)build/out/rust-modules-plus

# Forward host proxy settings into docker build.
DOCKER_BUILD_PROXY_ARGS = \
	$(if $(HTTP_PROXY),--build-arg HTTP_PROXY=$(HTTP_PROXY)) \
	$(if $(HTTPS_PROXY),--build-arg HTTPS_PROXY=$(HTTPS_PROXY)) \
	$(if $(http_proxy),--build-arg http_proxy=$(http_proxy)) \
	$(if $(https_proxy),--build-arg https_proxy=$(https_proxy)) \
	$(if $(NO_PROXY),--build-arg NO_PROXY=$(NO_PROXY))

# Comma needed inside $(if …) because Make interprets a bare comma as an argument separator.
comma := ,

# F5 Artifactory repo mirror settings.
# build/scripts/f5-repo.sh routes OS package repos through Artifactory when
# F5_REPO_TOKEN is set. Credentials are passed as Docker build secrets;
# non-secret config (host, repo names) goes as build-args.
# Builds work without any of these (public repos are used).
F5_REPO_USER  ?=## Artifactory user.
F5_REPO_TOKEN ?=## Artifactory token.
F5_REPO_HOST  ?=## Artifactory host.
F5_DEBIAN_REPO ?=## Artifactory remote-repo name for Debian packages.
F5_DEBIAN_SECURITY_REPO ?=## Artifactory remote-repo name for Debian security packages.
F5_UBUNTU_REPO ?=## Artifactory remote-repo name for Ubuntu (amd64) packages.
F5_UBUNTU_PORTS_REPO ?=## Artifactory remote-repo name for Ubuntu ports (arm64) packages.
F5_UBI_REPO   ?=## Artifactory remote-repo name for UBI packages.

DOCKER_BUILD_F5_REPO_ARGS = \
	$(if $(F5_REPO_TOKEN),--secret id=f5-repo-user$(comma)env=F5_REPO_USER --secret id=f5-repo-token$(comma)env=F5_REPO_TOKEN) \
	$(if $(F5_REPO_HOST),--build-arg F5_REPO_HOST=$(F5_REPO_HOST)) \
	$(if $(F5_DEBIAN_REPO),--build-arg F5_DEBIAN_REPO=$(F5_DEBIAN_REPO)) \
	$(if $(F5_DEBIAN_SECURITY_REPO),--build-arg F5_DEBIAN_SECURITY_REPO=$(F5_DEBIAN_SECURITY_REPO)) \
	$(if $(F5_UBUNTU_REPO),--build-arg F5_UBUNTU_REPO=$(F5_UBUNTU_REPO)) \
	$(if $(F5_UBUNTU_PORTS_REPO),--build-arg F5_UBUNTU_PORTS_REPO=$(F5_UBUNTU_PORTS_REPO)) \
	$(if $(F5_UBI_REPO),--build-arg F5_UBI_REPO=$(F5_UBI_REPO))

override NGINX_DOCKER_BUILD_OPTIONS += --build-arg NJS_DIR=$(NJS_DIR) --build-arg NGINX_CONF_DIR=$(NGINX_CONF_DIR) --build-arg BUILD_AGENT=$(BUILD_AGENT) --build-arg DOCKER_REGISTRY=$(DOCKER_REGISTRY) --build-arg GHCR_REGISTRY=$(GHCR_REGISTRY) $(DOCKER_BUILD_PROXY_ARGS) $(DOCKER_BUILD_F5_REPO_ARGS)

.DEFAULT_GOAL := help

ifneq (,$(findstring plus,$(MAKECMDGOALS)))
   PLUS_ENABLED = true
endif

.PHONY: help
help: Makefile ## Display this help
	@grep -hE '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "; printf "Usage:\n\n	make \033[36m<target>\033[0m [VARIABLE=value...]\n\nTargets:\n\n"}; {printf "	 \033[36m%-30s\033[0m %s\n", $$1, $$2}'
	@grep -hE '^(override )?[a-zA-Z_-]+ \??\+?= .*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = " \\??\\+?= .*?## "; printf "\nVariables:\n\n"}; {gsub(/override /, "", $$1); printf "	 \033[36m%-30s\033[0m %s\n", $$1, $$2}'

.PHONY: build-prod-images
build-prod-images: build-prod-ngf-image build-prod-nginx-image ## Build the NGF and nginx docker images for production

.PHONY: build-prod-images-with-plus
build-prod-images-with-plus: build-prod-ngf-image build-prod-nginx-plus-image ## Build the NGF and NGINX Plus docker images for production

.PHONY: build-images
build-images: build-ngf-image build-nginx-image ## Build the NGF and nginx docker images

.PHONY: build-images-with-plus
build-images-with-plus: build-ngf-image build-nginx-plus-image ## Build the NGF and NGINX Plus docker images

.PHONY: build-images-nap-waf
build-images-with-nap-waf: build-ngf-image build-nginx-plus-image-with-nap-waf ## Build the NGF and NGINX Plus with WAF docker images

.PHONY: build-prod-ngf-image
build-prod-ngf-image: TELEMETRY_ENDPOINT=$(PROD_TELEMETRY_ENDPOINT)
build-prod-ngf-image: build-ngf-image ## Build the NGF docker image for production

.PHONY: build-ngf-image
build-ngf-image: check-for-docker build ## Build the NGF docker image
	docker build --platform linux/$(GOARCH) --build-arg BUILD_AGENT=$(BUILD_AGENT) --build-arg DOCKER_BUILD_PROXY_ARGS="$(strip $(DOCKER_BUILD_PROXY_ARGS))" --build-arg DOCKER_REGISTRY=$(DOCKER_REGISTRY) --target $(strip $(TARGET)) -f $(SELF_DIR)build/$(if $(BUILD_OS),$(BUILD_OS)/)Dockerfile -t $(strip $(PREFIX)):$(strip $(TAG)) $(strip $(SELF_DIR))

.PHONY: build-rust-modules-oss
build-rust-modules-oss: check-for-docker ## Build the Rust NGINX modules for OSS NGINX
	docker build --platform linux/$(GOARCH) \
		$(strip $(NGINX_DOCKER_BUILD_OPTIONS)) \
		--target export --output type=local,dest=$(RUST_MODULES_OUT_OSS)/$(GOARCH) \
		-f $(SELF_DIR)build/Dockerfile.rustmodules $(SELF_DIR)

.PHONY: build-rust-modules-plus
build-rust-modules-plus: check-for-docker ## Build the Rust NGINX modules for NGINX Plus
	docker build --platform linux/$(GOARCH) \
		$(strip $(NGINX_DOCKER_BUILD_OPTIONS)) \
		--build-arg NGINX_VERSION=$(NGINX_PLUS_SOURCE_VERSION) \
		--target export --output type=local,dest=$(RUST_MODULES_OUT_PLUS)/$(GOARCH) \
		-f $(SELF_DIR)build/Dockerfile.rustmodules $(SELF_DIR)

.PHONY: build-prod-nginx-image
build-prod-nginx-image: build-nginx-image ## Build the custom nginx image for production

.PHONY: build-nginx-image
build-nginx-image: check-for-docker build-rust-modules-oss ## Build the custom nginx image
	docker build --platform linux/$(GOARCH) $(strip $(NGINX_DOCKER_BUILD_OPTIONS)) --build-arg RUST_MODULES_DIR=build/out/rust-modules-oss -f $(SELF_DIR)build/$(if $(BUILD_OS),$(BUILD_OS)/)Dockerfile.nginx -t $(strip $(NGINX_PREFIX)):$(strip $(TAG)) $(strip $(SELF_DIR))

.PHONY: build-prod-nginx-plus-image
build-prod-nginx-plus-image: build-nginx-plus-image ## Build the custom nginx plus image for production

.PHONY: build-nginx-plus-image
build-nginx-plus-image: check-for-docker build-rust-modules-plus ## Build the custom nginx plus image
	docker build --platform linux/$(GOARCH) $(strip $(NGINX_DOCKER_BUILD_OPTIONS)) --build-arg RUST_MODULES_DIR=build/out/rust-modules-plus $(strip $(NGINX_DOCKER_BUILD_PLUS_ARGS))  -f $(SELF_DIR)build/$(if $(BUILD_OS),$(BUILD_OS)/)Dockerfile.nginxplus -t $(strip $(NGINX_PLUS_PREFIX)):$(strip $(TAG)) $(strip $(SELF_DIR))

.PHONY: build-nginx-plus-image-with-nap-waf
build-nginx-plus-image-with-nap-waf: check-for-docker ## Build the custom nginx plus image with NAP WAF. Note that arm is NOT supported.
	@if [ $(GOARCH) = "arm64" ]; then \
		echo "\033[0;31mIMPORTANT:\033[0m The nginx-plus-waf image cannot be built for arm64 architecture and will be built for amd64."; \
	fi
	$(MAKE) build-rust-modules-plus GOARCH=amd64
	docker build --platform linux/amd64 $(strip $(NGINX_DOCKER_BUILD_OPTIONS)) --build-arg RUST_MODULES_DIR=build/out/rust-modules-plus $(strip $(NGINX_DOCKER_BUILD_PLUS_ARGS)) $(strip $(NGINX_DOCKER_BUILD_NAP_WAF_ARGS)) -f $(SELF_DIR)build/$(if $(BUILD_OS),$(BUILD_OS)/)Dockerfile.nginxplus -t $(strip $(NGINX_PLUS_PREFIX)):$(strip $(TAG)) $(strip $(SELF_DIR))

.PHONY: build-nginx-plus-image-with-nap-waf-dev
build-nginx-plus-image-with-nap-waf-dev: check-for-docker check-nap-waf-repo-url ## Build the custom nginx plus image with NAP WAF from dev repo. Requires NAP_WAF_REPO_URL env var.
	$(MAKE) build-rust-modules-plus GOARCH=amd64
	NGINX_PLUS_PREFIX=$(NGINX_PLUS_PREFIX) TAG=$(TAG) GOARCH=amd64 NJS_DIR=$(NJS_DIR) NGINX_CONF_DIR=$(NGINX_CONF_DIR) BUILD_AGENT=$(BUILD_AGENT) RUST_MODULES_DIR=build/out/rust-modules-plus $(SELF_DIR)scripts/build-nap-dev-image.sh

.PHONY: check-nap-waf-repo-url
check-nap-waf-repo-url:
ifndef NAP_WAF_REPO_URL
	$(error NAP_WAF_REPO_URL must be set. Example: export NAP_WAF_REPO_URL=https://your.artifactory.server/path/to/repo)
endif

.PHONY: check-for-docker
check-for-docker: ## Check if Docker is installed
	@docker -v || (code=$$?; printf "\033[0;31mError\033[0m: there was a problem with Docker\n"; exit $$code)

.PHONY: build
build: ## Build the binary
ifeq (${TARGET},local)
	@go version || (code=$$?; printf "\033[0;31mError\033[0m: unable to build locally\n"; exit $$code)
	CGO_ENABLED=0 GOOS=$(GOOS) GOARCH=$(GOARCH) go build -C $(SELF_DIR) -trimpath -a -ldflags "$(GO_LINKER_FLAGS)" $(ADDITIONAL_GO_BUILD_FLAGS) -o $(OUT_DIR)/gateway github.com/nginx/nginx-gateway-fabric/v2/cmd/gateway
endif

.PHONY: build-goreleaser
build-goreleaser: ## Build the binary using GoReleaser
	@goreleaser -v || (code=$$?; printf "\033[0;31mError\033[0m: there was a problem with GoReleaser. Follow the docs to install it https://goreleaser.com/install\n"; exit $$code)
	GOOS=linux GOPATH=$(shell go env GOPATH) GOARCH=$(GOARCH) goreleaser build --clean --snapshot --single-target

.PHONY: generate
generate: ## Run go generate
	go generate ./...

.PHONY: generate-crds
generate-crds: ## Generate CRDs and Go types using kubebuilder
	go run sigs.k8s.io/controller-tools/cmd/controller-gen@$(CONTROLLER_TOOLS_VERSION) crd object paths=./apis/... output:crd:artifacts:config=config/crd/bases
	./scripts/strip-crd-excludes.sh config/crd/bases
	kubectl kustomize config/crd >deploy/crds.yaml

.PHONY: install-crds
install-crds: ## Install CRDs
	kubectl kustomize $(SELF_DIR)config/crd | kubectl apply --server-side -f -

.PHONY: install-gateway-crds
install-gateway-crds: ## Install Gateway API CRDs
	kubectl kustomize $(SELF_DIR)config/crd/gateway-api/$(if $(filter true,$(ENABLE_EXPERIMENTAL)),experimental,standard) | kubectl apply --server-side -f -

.PHONY: uninstall-gateway-crds
uninstall-gateway-crds: ## Uninstall Gateway API CRDs
	kubectl kustomize $(SELF_DIR)config/crd/gateway-api/$(if $(filter true,$(ENABLE_EXPERIMENTAL)),experimental,standard) | kubectl delete -f -

.PHONY: install-inference-crds
install-inference-crds: ## Install Gateway API Inference Extension CRDs
	kubectl kustomize $(SELF_DIR)config/crd/inference-extension | kubectl apply -f -

.PHONY: install-gateway-link-crds
install-gateway-link-crds: ## Install the F5 CIS CRDs needed by GatewayLink (owned by F5, not by NGF)
	kubectl apply --server-side -f $(CIS_CRDS_URL)

.PHONY: uninstall-gateway-link-crds
uninstall-gateway-link-crds: ## Uninstall the F5 CIS CRDs
	kubectl delete -f $(CIS_CRDS_URL)

.PHONY: uninstall-inference-crds
uninstall-inference-crds: ## Uninstall Gateway API Inference Extension CRDs
	kubectl kustomize $(SELF_DIR)config/crd/inference-extension | kubectl delete -f -

.PHONY: generate-manifests
generate-manifests: ## Generate manifests using Helm.
	./scripts/generate-manifests.sh

generate-api-docs: ## Generate API docs
	go run github.com/ahmetb/gen-crd-api-reference-docs@$(GEN_CRD_API_REFERENCE_DOCS_VERSION) -config docs/api/config.json -template-dir docs/api -out-file docs/api/content.md -api-dir "github.com/nginx/nginx-gateway-fabric/v2/apis"

.PHONY: generate-helm-docs
generate-helm-docs: ## Generate the Helm chart documentation
	go run github.com/norwoodj/helm-docs/cmd/helm-docs@$(HELM_DOCS_VERSION) --chart-search-root=charts --template-files _templates.gotmpl --template-files README.md.gotmpl

.PHONY: generate-helm-schema
generate-helm-schema: ## Generate the Helm chart schema
	go run github.com/dadav/helm-schema/cmd/helm-schema@$(HELM_SCHEMA_VERSION) --chart-search-root=charts --add-schema-reference "--skip-auto-generation=required,additionalProperties" --append-newline

.PHONY: helm-unit-test
helm-unit-test: ## run helm unittest on the helm chart
	helm plugin install $(HELM_UNITTEST_INSTALL); \
	helm unittest $(CHART_DIR)

.PHONY: generate-policies
generate-policies: ## Generate apis/v1alpha{1,2}/policy_methods.go by scanning policy type files (gateway.networking.k8s.io/policy label).
	go run apis/policygen.go -package v1alpha1 -output apis/v1alpha1/policy_methods.go
	go run apis/policygen.go -package v1alpha2 -output apis/v1alpha2/policy_methods.go

.PHONY: generate-all
generate-all: generate generate-crds generate-helm-schema generate-manifests generate-api-docs generate-helm-docs generate-policies verify-operator-rbac ## Generate all the necessary files

.PHONY: verify-operator-rbac
verify-operator-rbac: ## Verify operator RBAC is in sync with Helm chart
	@./operators/scripts/verify-rbac-sync.sh

.PHONY: clean
clean: ## Clean the build
	-rm -r $(OUT_DIR)

.PHONY: clean-go-cache
clean-go-cache: ## Clean go cache
	@go clean -modcache

.PHONY: deps
deps: ## Add missing and remove unused modules, verify deps and download them to local cache
	@go mod tidy && go mod verify && go mod download

.PHONY: create-kind-cluster
create-kind-cluster: ## Create a kind cluster
	@kind version || (code=$$?; printf "\033[0;31mError\033[0m: there was a problem with kind. Follow the docs to install it https://kind.sigs.k8s.io/docs/user/quick-start/\n"; exit $$code)
	kind create cluster --image kindest/node:$(KIND_K8S_VERSION) --config $(KIND_CONFIG_FILE)

.PHONY: delete-kind-cluster
delete-kind-cluster: ## Delete kind cluster
	kind delete cluster

.PHONY: fmt
fmt: ## Run go fmt against code
	go fmt ./...

.PHONY: njs-fmt
njs-fmt: ## Run prettier against the njs httpmatches module
	docker run --rm -w /modules \
		-v $(CURDIR)/internal/controller/nginx/modules:/modules/ \
		node:${NODE_VERSION} \
		/bin/bash -c "npm ci && npm run format"

.PHONY: vet
vet: ## Run go vet against code
	go vet ./...

.PHONY: lint
lint: ## Run golangci-lint and logcheck against code
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION) run --fix
	$(MAKE) logcheck

.PHONY: logcheck
logcheck: # Run gardener's logcheck against code
	go run github.com/gardener/gardener/hack/tools/logcheck@$(LOGCHECK_VERSION) ./...

.PHONY: unit-test
unit-test: ## Run unit tests for the go code
	go test ./cmd/... ./internal/... -buildvcs -race -shuffle=on -coverprofile=coverage.out -covermode=atomic
	go tool cover -html=coverage.out -o cover.html

.PHONY: njs-unit-test
njs-unit-test: ## Run unit tests for the njs httpmatches module
	docker run --rm -w /modules \
		-v $(CURDIR)/internal/controller/nginx/modules:/modules/ \
		node:${NODE_VERSION} \
		/bin/bash -c "npm ci && npm test && npm run clean"

.PHONY: rust-fmt
rust-fmt: ## Run rustfmt against all Rust nginx modules
	@set -e; for crate in $(RUST_CRATES); do \
		echo "rustfmt: $$crate"; \
		docker run --rm -w /modules \
			-v $(CURDIR)/$(RUST_MODULES_DIR)/$$crate:/modules/ \
			rust:${RUST_VERSION} \
			/bin/bash -c "rustup component add rustfmt && cargo fmt"; \
	done

# Per-crate build/test environment image (toolchain + nginx source), tagged <crate>-test.
# Built once and reused by rust-lint and rust-unit-test. Because it contains no
# module source and no test execution, caching it is safe: lint/tests run via
# `docker run` against bind-mounted source below and can never be cache-skipped.
# Must be used inside a shell loop that sets $$crate.
RUST_DOCKER_RUN = docker run --rm -w /modules \
	-v $(CURDIR)/$(RUST_MODULES_DIR)/$$crate:/modules/ \
	-v $$crate-cargo-registry:/usr/local/cargo/registry \
	-e CARGO_TARGET_DIR=/tmp/target \
	$$crate-test

.PHONY: rust-test-image
rust-test-image: ## Build the lint/test environment image for each Rust nginx module
	@set -e; for crate in $(RUST_CRATES); do \
		docker build -f $(RUST_MODULES_DIR)/$$crate/Dockerfile.testing --target base \
			-t $$crate-test $(RUST_MODULES_DIR)/$$crate; \
	done

.PHONY: rust-lint
rust-lint: rust-test-image ## Run clippy against all Rust nginx modules
	@set -e; for crate in $(RUST_CRATES); do \
		echo "clippy: $$crate"; \
		$(RUST_DOCKER_RUN) cargo clippy --lib --tests -- -D warnings; \
	done

.PHONY: rust-unit-test
rust-unit-test: rust-test-image ## Run unit tests for all Rust nginx modules
	@set -e; for crate in $(RUST_CRATES); do \
		echo "cargo test: $$crate"; \
		$(RUST_DOCKER_RUN) cargo test --lib; \
	done

.PHONY: lint-helm
lint-helm: ## Run the helm chart linter
	docker run --pull always --rm -v $(CURDIR):/nginx-gateway-fabric -w /nginx-gateway-fabric quay.io/helmpack/chart-testing:$(CHART_TESTING_VERSION) ct lint --config .ct.yaml

.PHONY: test-release-scripts
test-release-scripts: ## Run the tests for the release helper scripts
	.github/scripts/release-scripts_test.sh

.PHONY: test-copy-images
test-copy-images: ## Run the tests for the image promotion script
	.github/scripts/copy-images_test.sh

.PHONY: test-promote-release-branch
test-promote-release-branch: ## Run the tests for the release branch promotion script
	.github/scripts/promote-release-branch_test.sh

.PHONY: test-cherry-pick-inward
test-cherry-pick-inward: ## Run the tests for the inward cherry-pick script
	.github/scripts/cherry-pick-inward_test.sh

.PHONY: bump-nginx-versions
bump-nginx-versions: ## Show or update the pinned NGINX, Plus and WAF versions (see --help)
	.github/scripts/bump-nginx-versions.sh $(ARGS)

.PHONY: test-bump-nginx-versions
test-bump-nginx-versions: ## Run the tests for the version bump script
	.github/scripts/bump-nginx-versions_test.sh

.PHONY: test-release-manifest
test-release-manifest: ## Run the tests for the release manifest script
	.github/scripts/emit-release-manifest_test.sh

.PHONY: test-verify-release-manifest
test-verify-release-manifest: ## Run the tests for the release manifest verifier
	.github/scripts/verify-release-manifest_test.sh

.PHONY: test-release-assets
test-release-assets: ## Run the tests for staging and fetching the release assets
	.github/scripts/stage-release-assets_test.sh
	.github/scripts/fetch-release-assets_test.sh

.PHONY: lint-workflow-gating
lint-workflow-gating: ## Check that every publishing step is gated on the repository
	.github/scripts/validate-workflow-gating.sh

.PHONY: test-workflow-gating
test-workflow-gating: ## Run the tests for the publishing gating validator
	.github/scripts/validate-workflow-gating_test.sh

.PHONY: lint-job-gating
lint-job-gating: ## Check that every workflow job states which repository it runs in
	.github/scripts/validate-job-gating.sh

.PHONY: test-job-gating
test-job-gating: ## Run the tests for the workflow gating validator
	.github/scripts/validate-job-gating_test.sh

.PHONY: load-images
load-images: ## Load NGF and NGINX images on configured kind cluster.
	kind load docker-image $(PREFIX):$(TAG) $(NGINX_PREFIX):$(TAG)

.PHONY: load-images-with-plus
load-images-with-plus: ## Load NGF and NGINX Plus images on configured kind cluster.
	kind load docker-image $(PREFIX):$(TAG) $(NGINX_PLUS_PREFIX):$(TAG)

.PHONY: install-ngf-local-build
install-ngf-local-build: build-images load-images helm-install-local ## Install NGF from local build on configured kind cluster.

.PHONY: install-ngf-local-build-with-plus
install-ngf-local-build-with-plus: check-for-plus-usage-endpoint build-images-with-plus load-images-with-plus helm-install-local-with-plus ## Install NGF with NGINX Plus from local build on configured kind cluster.

.PHONY: install-ngf-local-build-with-waf
install-ngf-local-build-with-waf: PLUS_ENABLED=true
install-ngf-local-build-with-waf: check-for-plus-usage-endpoint build-images-with-nap-waf load-images-with-plus helm-install-local-with-waf ## Install NGF with NGINX Plus from local build on configured kind cluster.

.PHONY: helm-install-local
helm-install-local: install-gateway-crds ## Helm install NGF on configured kind cluster with local images. To build, load, and install with helm run make install-ngf-local-build.
	@if [ "$(ENABLE_INFERENCE_EXTENSION)" = "true" ]; then \
		$(MAKE) install-inference-crds; \
	fi
	helm install nginx-gateway $(CHART_DIR) --set nginx.image.repository=$(NGINX_PREFIX) --create-namespace --wait --set nginxGateway.image.pullPolicy=$(PULL_POLICY) --set nginx.service.type=$(NGINX_SERVICE_TYPE) --set nginxGateway.image.repository=$(PREFIX) --set nginxGateway.image.tag=$(TAG) --set nginx.image.tag=$(TAG) --set nginx.image.pullPolicy=$(PULL_POLICY) --set nginxGateway.gwAPIExperimentalFeatures.enable=$(ENABLE_EXPERIMENTAL) $(HELM_PULL_SECRET_PARAMETERS) -n nginx-gateway $(HELM_PARAMETERS)

.PHONY: helm-install-local-with-plus
helm-install-local-with-plus: check-for-plus-usage-endpoint install-gateway-crds ## Helm install NGF with NGINX Plus on configured kind cluster with local images. To build, load, and install with helm run make install-ngf-local-build-with-plus.
	@if [ "$(ENABLE_INFERENCE_EXTENSION)" = "true" ]; then \
		$(MAKE) install-inference-crds; \
	fi
	kubectl create namespace nginx-gateway || true
	kubectl -n nginx-gateway create secret generic nplus-license --from-file $(PLUS_LICENSE_FILE) || true
	helm install nginx-gateway $(CHART_DIR) --set nginx.image.repository=$(NGINX_PLUS_PREFIX) --wait --set nginxGateway.image.pullPolicy=$(PULL_POLICY) --set nginx.service.type=$(NGINX_SERVICE_TYPE) --set nginxGateway.image.repository=$(PREFIX) --set nginxGateway.image.tag=$(TAG) --set nginx.image.tag=$(TAG) --set nginx.image.pullPolicy=$(PULL_POLICY) --set nginxGateway.gwAPIExperimentalFeatures.enable=$(ENABLE_EXPERIMENTAL) $(HELM_PULL_SECRET_PARAMETERS) -n nginx-gateway --set nginx.plus=true --set nginx.usage.endpoint=$(PLUS_USAGE_ENDPOINT) $(HELM_PARAMETERS)

.PHONY: helm-install-local-with-waf
helm-install-local-with-waf: PLUS_ENABLED=true
helm-install-local-with-waf: check-for-plus-usage-endpoint install-gateway-crds ## Helm install NGF with NGINX Plus on configured kind cluster with local images. To build, load, and install with helm run make install-ngf-local-build-with-plus.
	@if [ "$(ENABLE_INFERENCE_EXTENSION)" = "true" ]; then \
		$(MAKE) install-inference-crds; \
	fi
	kubectl create namespace nginx-gateway || true
	kubectl -n nginx-gateway create secret generic nplus-license --from-file $(PLUS_LICENSE_FILE) || true
	helm install nginx-gateway $(CHART_DIR) --set nginx.image.repository=$(NGINX_PLUS_PREFIX) --wait --set nginxGateway.image.pullPolicy=$(PULL_POLICY) --set nginx.service.type=$(NGINX_SERVICE_TYPE) --set nginxGateway.image.repository=$(PREFIX) --set nginxGateway.image.tag=$(TAG) --set nginx.image.tag=$(TAG) --set nginx.image.pullPolicy=$(PULL_POLICY) --set nginxGateway.gwAPIExperimentalFeatures.enable=$(ENABLE_EXPERIMENTAL) $(HELM_PULL_SECRET_PARAMETERS) -n nginx-gateway --set nginx.plus=true --set nginx.usage.endpoint=$(PLUS_USAGE_ENDPOINT) $(HELM_WAF_PARAMETERS) $(HELM_PARAMETERS)

.PHONY: check-for-plus-usage-endpoint
check-for-plus-usage-endpoint: ## Checks that the PLUS_USAGE_ENDPOINT is set in the environment. This env var is required when deploying or testing with N+. Only enforced when PLUS_ENABLED=true.
	@if [ "$(PLUS_ENABLED)" = "true" ] && [ -z "$(PLUS_USAGE_ENDPOINT)" ]; then \
		echo "PLUS_USAGE_ENDPOINT must be defined in your environment" >&2; \
		exit 1; \
	fi

.PHONY: create-image-pull-secret
create-image-pull-secret: ## Creates the nginx-plus-registry-secret image pull secret in the nginx-gateway namespace using dockerconfig.jwt
	kubectl create namespace nginx-gateway || true
	test -f $(REGISTRY_JWT_FILE) || { echo "Error: $(REGISTRY_JWT_FILE) not found"; exit 1; }; \
	JWT=$$(tr -d '[:space:]' < $(REGISTRY_JWT_FILE)); \
	test -n "$$JWT" || { echo "Error: $(REGISTRY_JWT_FILE) is empty"; exit 1; }; \
	kubectl create secret docker-registry $(NGINX_IMAGE_PULL_SECRET) \
		--docker-server=$(NGINX_IMAGE_PULL_SERVER) \
		--docker-username=$$JWT \
		--docker-password=none \
		-n nginx-gateway \
		--dry-run=client -o yaml | kubectl apply -f -

# Debug Targets
.PHONY: debug-build
debug-build: GO_LINKER_FLAGS=$(GO_LINKER_FlAGS_VARS)
debug-build: ADDITIONAL_GO_BUILD_FLAGS=-gcflags "all=-N -l"
debug-build: build ## Build binary with debug info, symbols, and no optimizations

.PHONY: debug-build-dlv-image
debug-build-dlv-image: check-for-docker ## Build the dlv debugger image.
	docker build --platform linux/$(GOARCH) -f debug/Dockerfile -t dlv-debug:edge .

.PHONY: debug-build-images
debug-build-images: debug-build build-ngf-image build-nginx-image debug-build-dlv-image ## Build all images used in debugging.

.PHONY: debug-build-images-with-plus
debug-build-images-with-plus: debug-build build-ngf-image build-nginx-plus-image debug-build-dlv-image ## Build all images with NGINX plus used in debugging.

.PHONY: debug-load-images
debug-load-images: load-images ## Load all images used in debugging to kind cluster.
	kind load docker-image dlv-debug:edge

.PHONY: debug-load-images-with-plus
debug-load-images-with-plus: load-images-with-plus ## Load all images with NGINX Plus used in debugging to kind cluster.
	kind load docker-image dlv-debug:edge

.PHONY: debug-install-local-build
debug-install-local-build: debug-build-images debug-load-images helm-install-local ## Install NGF from local build using debug NGF binary on configured kind cluster.

.PHONY: debug-install-local-build-with-plus
debug-install-local-build-with-plus: debug-build-images-with-plus debug-load-images-with-plus helm-install-local-with-plus ## Install NGF with NGINX Plus from local build using debug NGF binary on configured kind cluster.

.PHONY: dev-all
dev-all: deps fmt njs-fmt rust-fmt vet lint unit-test njs-unit-test rust-unit-test ## Run all the development checks
