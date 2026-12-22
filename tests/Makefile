CI ?= false
CLUSTER_NAME ?= kind
TEST_OUTDIR ?=## Directory for structured test logs and result.json (empty = local dev, no file output)
CONFORMANCE_PREFIX = conformance-test-runner## Prefix for the conformance test runner image
CONFORMANCE_TAG = latest## Tag for the conformance test runner image
GATEWAY_CLASS = nginx## Gateway class to use
GINKGO_FLAGS =
GINKGO_LABEL =
GINKGO_PROCS ?= 4
GITHUB_OUTPUT =
GW_API_VERSION ?= $(shell sed -n 's/.*ref=v\(.*\)/\1/p' ../config/crd/gateway-api/standard/kustomization.yaml)## Supported Gateway API version from current NGF
GW_API_PREV_VERSION ?= 1.6.3## Supported Gateway API version from previous NGF release
GW_SERVICE_TYPE = NodePort## Service type to use for the gateway
GATEWAYLINK_LABEL ?= gatewaylink## GatewayLink label filter
BIGIP_MGMT_PORT ?= 8443## BIG-IP management/iControl REST port
NGF_VERSION ?= edge## NGF version to be tested
IMAGE_SOURCE ?= build## Where test images come from: build (loaded into kind) or registry (pulled)
# Mirrors the derivation in the root Makefile. Defined here too because this
# file is read first and includes that one, so whichever sets it first wins.
PULL_POLICY ?= $(if $(filter registry,$(IMAGE_SOURCE)),IfNotPresent,Never)## Pull policy for the images
NGINX_CONF_DIR = internal/controller/nginx/conf
STANDARD_CONFORMANCE_PROFILES = GATEWAY-HTTP,GATEWAY-GRPC,GATEWAY-TLS,GATEWAY-TCP,GATEWAY-UDP
EXPERIMENTAL_CONFORMANCE_PROFILES =
CONFORMANCE_PROFILES = $(STANDARD_CONFORMANCE_PROFILES) # by default we use the standard conformance profiles. If experimental is enabled we override this and add the experimental profiles.
SUPPORTED_EXTENDED_FEATURES_OPENSHIFT = HTTPRouteQueryParamMatching,HTTPRouteMethodMatching,HTTPRoutePortRedirect,HTTPRouteSchemeRedirect,HTTPRouteHostRewrite,HTTPRoutePathRewrite,GatewayPort8080,GatewayAddressEmpty,HTTPRouteResponseHeaderModification,HTTPRoutePathRedirect,GatewayHTTPListenerIsolation,GatewayInfrastructurePropagation,HTTPRouteRequestMirror,HTTPRouteRequestMultipleMirrors,HTTPRouteRequestPercentageMirror,HTTPRouteBackendProtocolWebSocket,HTTPRouteParentRefPort,HTTPRouteDestinationPortMatching,HTTPRouteHTTPSListenerDetectMisdirectedRequests,GatewayBackendClientCertificate
SKIP_TESTS_OPENSHIFT = HTTPRouteServiceTypes,TLSRouteHostnameIntersection,TLSRouteInvalidBackendRefNonexistent,TLSRouteInvalidBackendRefUnknownKind,TLSRouteInvalidNoMatchingListenerHostname,TLSRouteInvalidNoMatchingListener,TLSRouteInvalidReferenceGrant,TLSRouteListenerPassthroughSupportedKinds,TLSRouteListenerTerminateNotSupported,TLSRouteSimpleSameNamespace
SKIP_TESTS =
SECURITY_CONTACT = nginx-NGFSecurityAlerts@f5.com## Security contact added to the conformance report
CEL_TEST_TARGET =

# renovate: datasource=github-releases depName=F5Networks/f5-appsvcs-extension
AS3_VERSION = v3.56.0

# Check if ENABLE_EXPERIMENTAL is true
# ifeq ($(ENABLE_EXPERIMENTAL),true)
#     # If true, add the experimental conformance profiles
#     CONFORMANCE_PROFILES = $(EXPERIMENTAL_CONFORMANCE_PROFILES),$(STANDARD_CONFORMANCE_PROFILES)
# endif

ifneq ($(GINKGO_LABEL),)
	override GINKGO_FLAGS += --label-filter "$(GINKGO_LABEL)"
endif

ifeq ($(CI),true)
	GITHUB_OUTPUT := --github-output
endif

.PHONY: update-go-modules
update-go-modules: ## Update the gateway-api go modules to latest main version
	cd .. && go get -u sigs.k8s.io/gateway-api@main && go mod tidy
	go get -u sigs.k8s.io/gateway-api@main
	go get sigs.k8s.io/gateway-api-inference-extension/conformance@v1.6.2 sigs.k8s.io/gateway-api-inference-extension@v1.6.2
	go mod edit \
		-replace=sigs.k8s.io/gateway-api=sigs.k8s.io/gateway-api@$$(go list -m -f '{{.Version}}' sigs.k8s.io/gateway-api@main) \
		-replace=sigs.k8s.io/gateway-api/conformance=sigs.k8s.io/gateway-api/conformance@$$(go list -m -f '{{.Version}}' sigs.k8s.io/gateway-api/conformance@main)
	go mod tidy

.PHONY: build-test-runner-image
build-test-runner-image: ## Build conformance test runner image
	docker build --platform $(GOOS)/$(GOARCH) -t $(CONFORMANCE_PREFIX):$(CONFORMANCE_TAG) -f conformance/Dockerfile ./..

.PHONY: build-crossplane-image
build-crossplane-image: ## Build the crossplane image
	docker build --platform $(GOOS)/$(GOARCH) --build-arg NGINX_CONF_DIR=$(NGINX_CONF_DIR) -t nginx-crossplane:latest -f framework/crossplane/Dockerfile ..

.PHONY: run-conformance-tests
run-conformance-tests: ## Run conformance tests
	kind load docker-image $(CONFORMANCE_PREFIX):$(CONFORMANCE_TAG) --name $(CLUSTER_NAME)
	kubectl apply -f conformance/conformance-rbac.yaml
	kubectl run -i conformance \
		--image=$(CONFORMANCE_PREFIX):$(CONFORMANCE_TAG) --image-pull-policy=Never \
		--overrides='{ "spec": { "serviceAccountName": "conformance" }	}' \
		--restart=Never -- sh -c "go test -v -timeout 30m -parallel 8 -run TestConformance . -tags conformance,experimental -args --gateway-class=$(GATEWAY_CLASS) \
						        --version=$(NGF_VERSION) --skip-tests=$(SKIP_TESTS) --conformance-profiles=$(CONFORMANCE_PROFILES) \
								--report-output=output.txt; cat output.txt" | tee output.txt
	./scripts/check-pod-exit-code.sh conformance
	sed -e '1,/CONFORMANCE PROFILE/d' output.txt > conformance-profile.yaml
	rm output.txt
	# FIXME(ciarams87): set Implementation.SecurityContact in conformance_test.go once sigs.k8s.io/gateway-api/conformance >= v1.8 is used, and remove this.
	SECURITY_CONTACT=$(SECURITY_CONTACT) yq -i --yaml-compact-seq-indent '.implementation.securityContact = strenv(SECURITY_CONTACT) | .implementation |= sort_keys(.)' conformance-profile.yaml
	grpc_core_result=`yq '.profiles[] | select(.name == "GATEWAY-GRPC") | .core.result' conformance-profile.yaml`; \
	tls_core_result=`yq '.profiles[] | select(.name == "GATEWAY-TLS") | .core.result' conformance-profile.yaml`; \
	tcp_core_result=`yq '.profiles[] | select(.name == "GATEWAY-TCP") | .core.result' conformance-profile.yaml`; \
	udp_core_result=`yq '.profiles[] | select(.name == "GATEWAY-UDP") | .core.result' conformance-profile.yaml`; \
	http_core_result=`yq '.profiles[] | select(.name == "GATEWAY-HTTP") | .core.result' conformance-profile.yaml`; \
	http_extended_result=`yq '.profiles[] | select(.name == "GATEWAY-HTTP") | .extended.result' conformance-profile.yaml`; \
	if [ "$$grpc_core_result" != "failure" ] && [ "$$tls_core_result" != "failure" ] && [ "$$tcp_core_result" != "failure" ] && [ "$$udp_core_result" != "failure" ] && [ "$$http_core_result" != "failure" ] && [ "$$http_extended_result" != "failure" ] ; then \
		exit 0; \
	else \
		exit 2; \
	fi

.PHONY: run-conformance-tests-openshift
run-conformance-tests-openshift: ## Run conformance tests on OpenShift (skips tests incompatible with OpenShift)
	kubectl apply -f conformance/conformance-rbac.yaml
	kubectl run -i conformance \
		--image=$(CONFORMANCE_PREFIX):$(CONFORMANCE_TAG) --image-pull-policy=Always \
		--overrides='{ "spec": { "serviceAccountName": "conformance" }	}' \
		--restart=Never -- sh -c "go test -v -timeout 30m -parallel 8 -run TestConformance . -tags conformance,experimental -args --gateway-class=$(GATEWAY_CLASS) \
						        --supported-features=$(SUPPORTED_EXTENDED_FEATURES_OPENSHIFT) --version=$(NGF_VERSION) --skip-tests=$(SKIP_TESTS_OPENSHIFT) --conformance-profiles=$(CONFORMANCE_PROFILES) \
								--allow-crds-mismatch --report-output=output.txt; cat output.txt" | tee output.txt
	./scripts/check-pod-exit-code.sh conformance
	sed -e '1,/CONFORMANCE PROFILE/d' output.txt > conformance-profile.yaml
	rm output.txt
	# FIXME(ciarams87): set Implementation.SecurityContact in conformance_test.go once sigs.k8s.io/gateway-api/conformance >= v1.8 is used, and remove this.
	SECURITY_CONTACT=$(SECURITY_CONTACT) yq -i --yaml-compact-seq-indent '.implementation.securityContact = strenv(SECURITY_CONTACT) | .implementation |= sort_keys(.)' conformance-profile.yaml
	grpc_core_result=`yq '.profiles[] | select(.name == "GATEWAY-GRPC") | .core.result' conformance-profile.yaml`; \
	tls_core_result=`yq '.profiles[] | select(.name == "GATEWAY-TLS") | .core.result' conformance-profile.yaml`; \
	http_core_result=`yq '.profiles[] | select(.name == "GATEWAY-HTTP") | .core.result' conformance-profile.yaml`; \
	http_extended_result=`yq '.profiles[] | select(.name == "GATEWAY-HTTP") | .extended.result' conformance-profile.yaml`; \
	if [ "$$grpc_core_result" != "failure" ] && [ "$$tls_core_result" != "failure" ] && [ "$$http_core_result" != "failure" ] && [ "$$http_extended_result" != "failure" ] ; then \
		exit 0; \
	else \
		exit 2; \
	fi

.PHONY: run-inference-conformance-tests
run-inference-conformance-tests: ## Run inference conformance tests
	kind load docker-image $(CONFORMANCE_PREFIX):$(CONFORMANCE_TAG) --name $(CLUSTER_NAME)
	kubectl apply -f conformance/conformance-rbac.yaml
	kubectl run -i conformance-inference \
		--image=$(CONFORMANCE_PREFIX):$(CONFORMANCE_TAG) --image-pull-policy=Never \
		--overrides='{ "spec": { "serviceAccountName": "conformance" }	}' \
		--restart=Never -- sh -c "go test -v -timeout 15m -run TestInferenceExtensionConformance . -tags conformance -args --gateway-class=$(GATEWAY_CLASS) \
		--version=$(NGF_VERSION) \
		--report-output=output.txt; cat output.txt" | tee output.txt
	./scripts/check-pod-exit-code.sh conformance-inference
	sed -e '1,/GatewayAPIInferenceExtensionVersion/d' output.txt > conformance-profile-inference.yaml
	rm output.txt
	core_result=`yq '.profiles[0].core.result' conformance-profile-inference.yaml`; \
	if [ "$$core_result" != "failure" ] ; then \
		exit 0; \
	else \
		exit 2; \
	fi

.PHONY: cleanup-conformance-tests
cleanup-conformance-tests: ## Clean up conformance tests fixtures
	kubectl delete pod conformance --ignore-not-found
	kubectl delete pod conformance-inference --ignore-not-found
	kubectl delete -f conformance/conformance-rbac.yaml --ignore-not-found


.PHONY: reset-go-modules
reset-go-modules: ## Reset the go modules changes
	git checkout -- ../go.mod ../go.sum go.mod go.sum

-include ../Makefile

# Check if PLUS_ENABLED is true
ifeq ($(PLUS_ENABLED),true)
	# If true, set NGINX_PREFIX to $NGINX_PLUS_PREFIX
	NGINX_PREFIX := $(NGINX_PLUS_PREFIX)
endif

.PHONY: setup-gcp-and-run-nfr-tests
setup-gcp-and-run-nfr-tests: create-gke-router create-and-setup-vm nfr-test ## Create and setup a GKE router and GCP VM for tests and run the NFR tests

.PHONY: setup-gcp-and-run-gatewaylink-tests
setup-gcp-and-run-gatewaylink-tests: create-gke-router create-and-setup-vm create-bigip-vm gatewaylink-test ## Setup GKE + VM + BIG-IP and run the GatewayLink test

.PHONY: create-gke-cluster
create-gke-cluster: ## Create a GKE cluster
	./scripts/create-gke-cluster.sh $(CI)

.PHONY: create-and-setup-vm
create-and-setup-vm: ## Create and setup a GCP VM for tests
	./scripts/create-and-setup-gcp-vm.sh

.PHONY: create-gke-router
create-gke-router: ## Create a GKE router to allow egress traffic from private nodes (allows for external image pulls)
	./scripts/create-gke-router.sh

.PHONY: create-bigip-vm
create-bigip-vm: ## Create a BIG-IP VE instance for the GatewayLink test
	AS3_VERSION=$(AS3_VERSION) ./scripts/create-bigip-vm.sh

.PHONY: cleanup-bigip-vm
cleanup-bigip-vm: ## Delete the BIG-IP VE instance and its firewall rule
	./scripts/cleanup-bigip-vm.sh

.PHONY: sync-files-to-vm
sync-files-to-vm: ## Syncs your local NGF files with the NGF repo on the VM
	./scripts/sync-files-to-vm.sh

.PHONY: nfr-test
nfr-test: GOARCH=amd64
nfr-test: check-for-plus-usage-endpoint build-crossplane-image  ## Run the NFR tests on a GCP VM
	./scripts/push-crossplane-image.sh
	CI=$(CI) ./scripts/run-tests-gcp-vm.sh

.PHONY: start-longevity-test
start-longevity-test: export START_LONGEVITY=true
start-longevity-test: nfr-test ## Start the longevity test to run for 3 days in GKE

.PHONY: stop-longevity-test
stop-longevity-test: export STOP_LONGEVITY=true
stop-longevity-test: nfr-test ## Stop the longevity test and collects results

WAF_PLM_ENABLED ?= false## Set to true to enable WAF+PLM longevity scenario (requires NGINX Plus + WAF images, amd64)

.PHONY: ipv6-tests
ipv6-tests: GOARCH=amd64
ipv6-tests: ## Example usage: make ipv6-tests TAG=release-X.Y-rc
	./ipv6/run-ipv6-test.sh $(TAG)


.PHONY: .vm-nfr-test
.vm-nfr-test: ## Runs the NFR tests on the GCP VM (called by `nfr-test`)
	CGO_ENABLED=1 go run github.com/onsi/ginkgo/v2/ginkgo --race --randomize-all --randomize-suites --keep-going --fail-on-pending \
		--trace -r -v --buildvcs --force-newlines $(GITHUB_OUTPUT) --flake-attempts=1 --show-node-events --output-interceptor-mode=none \
		--label-filter "nfr" $(GINKGO_FLAGS) --timeout 5h ./suite --  --gateway-api-version=$(GW_API_VERSION) \
		--gateway-api-prev-version=$(GW_API_PREV_VERSION) --image-tag=$(TAG) --version-under-test=$(NGF_VERSION) \
		--ngf-image-repo=$(PREFIX) --nginx-image-repo=$(NGINX_PREFIX) --nginx-plus-image-repo=$(NGINX_PLUS_PREFIX) \
		--pull-policy=$(PULL_POLICY) --service-type=$(GW_SERVICE_TYPE) \
		--plus-enabled=$(PLUS_ENABLED) --plus-license-file-name=$(PLUS_LICENSE_FILE) \
		--plus-usage-endpoint=$(PLUS_USAGE_ENDPOINT) --gke-project=$(GKE_PROJECT) \
        --waf-enabled=$(WAF_PLM_ENABLED) $(if $(or $(filter true,$(PLUS_ENABLED)),$(filter true,$(WAF_PLM_ENABLED)),$(filter registry,$(IMAGE_SOURCE))),--nginx-image-jwt-file-name=$(REGISTRY_JWT_FILE)) \
		$(if $(filter registry,$(IMAGE_SOURCE)),--nginx-plus-waf-image-repo=$(PREFIX)/nginx-plus-f5waf )$(if $(TEST_OUTDIR),--test-outdir=$(TEST_OUTDIR))

.PHONY: gatewaylink-test
gatewaylink-test: ## Run the GatewayLink integration test on a GCP VM against a BIG-IP
	CI=$(CI) ./scripts/run-gatewaylink-tests-gcp-vm.sh

.PHONY: .vm-gatewaylink-test
.vm-gatewaylink-test: ## Runs the GatewayLink test on the GCP VM (called by `gatewaylink-test`)
	CGO_ENABLED=1 go run github.com/onsi/ginkgo/v2/ginkgo --race --randomize-all --randomize-suites --keep-going --fail-on-pending \
		--trace -r -v --buildvcs --force-newlines $(GITHUB_OUTPUT) --flake-attempts=1 --show-node-events --output-interceptor-mode=none \
		--label-filter "$(GATEWAYLINK_LABEL)" $(GINKGO_FLAGS) --timeout 1h ./suite --  --gateway-api-version=$(GW_API_VERSION) \
		--gateway-api-prev-version=$(GW_API_PREV_VERSION) --image-tag=$(TAG) --version-under-test=$(NGF_VERSION) \
		--ngf-image-repo=$(PREFIX) --nginx-image-repo=$(NGINX_PREFIX) --nginx-plus-image-repo=$(NGINX_PLUS_PREFIX) \
		--pull-policy=$(PULL_POLICY) --service-type=$(GW_SERVICE_TYPE) \
		--plus-enabled=$(PLUS_ENABLED) --plus-license-file-name=$(PLUS_LICENSE_FILE) \
		--plus-usage-endpoint=$(PLUS_USAGE_ENDPOINT) --gke-project=$(GKE_PROJECT) \
		--gatewaylink-enabled=true --bigip-mgmt-port=$(BIGIP_MGMT_PORT) --bigip-vip=$(BIGIP_VIP) \
		--bigip-partition=$(BIGIP_PARTITION) --bigip-username=$(BIGIP_USERNAME) --bigip-password=$(BIGIP_PASSWORD) \
		--ipam-range=$(IPAM_RANGE) \
		$(if $(filter registry,$(IMAGE_SOURCE)),--nginx-image-jwt-file-name=$(REGISTRY_JWT_FILE)) \
		$(if $(TEST_OUTDIR),--test-outdir=$(TEST_OUTDIR))

.PHONY: test
test: build-crossplane-image build-guardrails-mock-image build-ext-auth-mock-image build-large-response-backend-image ## Runs the functional tests on your kind k8s cluster
	kind load docker-image nginx-crossplane:latest --name $(CLUSTER_NAME)
	kind load docker-image guardrails-mock:latest --name $(CLUSTER_NAME)
	kind load docker-image ext-auth-mock:latest --name $(CLUSTER_NAME)
	kind load docker-image large-response-backend:latest --name $(CLUSTER_NAME)
	go run github.com/onsi/ginkgo/v2/ginkgo --race --randomize-all --randomize-suites --keep-going --fail-on-pending \
		--trace -r -v --buildvcs --force-newlines $(GITHUB_OUTPUT) --procs $(GINKGO_PROCS) \
		--label-filter "functional" $(GINKGO_FLAGS) ./suite -- \
		--gateway-api-version=$(GW_API_VERSION) --gateway-api-prev-version=$(GW_API_PREV_VERSION) \
		--image-tag=$(TAG) --version-under-test=$(NGF_VERSION) \
		--ngf-image-repo=$(PREFIX) --nginx-image-repo=$(NGINX_PREFIX) --nginx-plus-image-repo=$(NGINX_PLUS_PREFIX) \
		--pull-policy=$(PULL_POLICY) --service-type=$(GW_SERVICE_TYPE) \
		--cluster-name=$(CLUSTER_NAME) --plus-enabled=$(PLUS_ENABLED) \
		--plus-license-file-name=$(PLUS_LICENSE_FILE) --plus-usage-endpoint=$(PLUS_USAGE_ENDPOINT) \
		$(if $(filter registry,$(IMAGE_SOURCE)),--nginx-image-jwt-file-name=$(REGISTRY_JWT_FILE)) \
		$(if $(TEST_OUTDIR),--test-outdir=$(TEST_OUTDIR))

.PHONY: test-with-plus
test-with-plus: PLUS_ENABLED=true
test-with-plus: check-for-plus-usage-endpoint test ## Runs the functional tests for NGF with NGINX Plus on your default k8s cluster

.PHONY: build-guardrails-mock-image
build-guardrails-mock-image: ## Build the guardrails mock (Guardrails API + mock LLM) image
	docker build --platform $(GOOS)/$(GOARCH) -t guardrails-mock:latest -f guardrails-mock/Dockerfile ..

.PHONY: build-ext-auth-mock-image
build-ext-auth-mock-image: ## Build the ExternalAuth mock (auth server + backend) image
	docker build --platform $(GOOS)/$(GOARCH) -t ext-auth-mock:latest -f ext-auth-mock/Dockerfile ..

.PHONY: build-large-response-backend-image
build-large-response-backend-image: ## Build the large-response backend image used by the ProxySettingsPolicy tests
	docker build --platform $(GOOS)/$(GOARCH) -t large-response-backend:latest -f large-response-backend/Dockerfile ..

.PHONY: cleanup-gcp
cleanup-gcp: cleanup-router cleanup-vm delete-gke-cluster ## Cleanup all GCP resources

.PHONY: cleanup-router
cleanup-router: ## Delete the GKE router
	./scripts/cleanup-router.sh

.PHONY: cleanup-vm
cleanup-vm: ## Delete the test GCP VM and delete the firewall rule
	./scripts/cleanup-vm.sh

.PHONY: delete-gke-cluster
delete-gke-cluster: ## Delete the GKE cluster
	./scripts/delete-gke-cluster.sh

.PHONY: add-local-ip-to-cluster
add-local-ip-to-cluster: ## Add local IP to the GKE cluster master-authorized-networks
	./scripts/add-local-ip-auth-networks.sh

.PHONY: update-firewall-with-local-ip
update-firewall-with-local-ip: ## Update the firewall rule with local IP address
	./scripts/update-firewall-with-local-ip.sh

HELM_PARAMETERS += --set nginxGateway.name=nginx-gateway --set nginx.service.type=ClusterIP --set nginxGateway.gwAPIInferenceExtension.enable=$(ENABLE_INFERENCE_EXTENSION)

ifeq ($(ENABLE_INFERENCE_EXTENSION),true)
HELM_PARAMETERS += --set 'nginxGateway.extraArgs={--epp-response-phase=headers}'
endif

# this target is used to install the gateway-api CRDs from the main branch (only used in the nightly CI job)
# it overrides the target in the main Makefile when the GW_API_VERSION is set to main
ifeq ($(GW_API_VERSION),main)
install-gateway-crds:
	kubectl kustomize "https://github.com/kubernetes-sigs/gateway-api/config/crd/$(if $(filter true,$(ENABLE_EXPERIMENTAL)),experimental,)?timeout=120&ref=main" | kubectl apply --server-side -f -
endif

.PHONY: install-ngf-local-no-build
install-ngf-local-no-build: load-images helm-install-local ## Install NGF from local build on configured kind cluster but do not build the NGF image

.PHONY: install-ngf-local-no-build-with-plus
install-ngf-local-no-build-with-plus: load-images-with-plus helm-install-local-with-plus ## Install NGF with Plus from local build on configured kind cluster but do not build the NGF image

.PHONY: uninstall-ngf
uninstall-ngf: ## Uninstall NGF on configured kind cluster
	-helm uninstall nginx-gateway -n nginx-gateway
	-make uninstall-gateway-crds
	-kubectl delete namespace nginx-gateway
	-kubectl kustomize ../config/crd | kubectl delete -f -
	@if [ "$(ENABLE_INFERENCE_EXTENSION)" = "true" ]; then \
		$(MAKE) uninstall-inference-crds; \
	fi

# The framework's own unit tests. These need no cluster, so unlike everything
# else in this module they run in ordinary CI. Named test-framework-unit rather
# than unit-test because the root Makefile is included above and owns that name.
.PHONY: test-framework-unit
test-framework-unit: ## Run the test framework's unit tests
	go test -race -shuffle=on ./framework/...

# Run CEL validation integration tests against a real cluster
.PHONY: test-cel-validation
test-cel-validation:
	-make install-crds || true;
	-make install-gateway-link-crds || true;
	@if [ -z "$(CEL_TEST_TARGET)" ]; then \
		echo "Running all tests in ./cel"; \
		go test -v ./cel; \
	else \
		echo "Running test: $(CEL_TEST_TARGET) in ./cel"; \
		go test -v ./cel -run "$(CEL_TEST_TARGET)"; \
	fi

NAP_VERSION = $(shell sed -n 's/^const Release[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' $(SELF_DIR)internal/framework/waf/waf.go)
# Follows the registry the NGF images are pulled from, so a build cannot mix
# staged NGINX packages with a production WAF compiler. `?=` expands lazily, so
# the pull server from the root Makefile included above resolves at use time.
NAP_REGISTRY ?= $(NGINX_IMAGE_PULL_SERVER)## Registry the WAF compiler image comes from
NAP_COMPILER_IMAGE = $(NAP_REGISTRY)/nap/waf-compiler:$(NAP_VERSION)
# Registry the WAF enforcer and config manager are pulled from. Empty keeps
# NGF's default; a staging run sets it so the sidecars match the compiler.
WAF_IMAGE_REGISTRY ?=## Registry the WAF sidecar images come from (default: NGF's built-in)
WAF_POLICY_DIR = $(SELF_DIR)tests/suite/manifests/waf-policy

NAP_COMPILE_RUN = docker run --rm -v $(SELF_DIR):$(SELF_DIR) $(NAP_COMPILER_IMAGE)

.PHONY: compile-waf-bundles
compile-waf-bundles: check-for-docker ## Compile NAP WAF policy bundles for functional tests. Requires Docker and access to private-registry.nginx.com.
	@echo "Compiling dataguard-blocking.tgz..."
	$(NAP_COMPILE_RUN) -p $(WAF_POLICY_DIR)/dataguard-blocking.json -o $(WAF_POLICY_DIR)/dataguard-blocking.tgz
	@echo "Compiling attack-signatures-blocking.tgz..."
	$(NAP_COMPILE_RUN) -p $(WAF_POLICY_DIR)/attack-signatures-blocking.json -o $(WAF_POLICY_DIR)/attack-signatures-blocking.tgz
	@echo "Compiling logconf.tgz..."
	$(NAP_COMPILE_RUN) -l $(WAF_POLICY_DIR)/log-illegal.json -o $(WAF_POLICY_DIR)/logconf.tgz
	@echo "WAF bundles compiled to $(WAF_POLICY_DIR)/"

.PHONY: compile-waf-bundles-ci
compile-waf-bundles-ci: check-for-docker ## Compile NAP WAF policy bundles for CI (Linux only).
	chmod o+w $(WAF_POLICY_DIR)
	@echo "Compiling dataguard-blocking.tgz..."
	-docker run --rm -v $(SELF_DIR):$(SELF_DIR) $(NAP_COMPILER_IMAGE) \
		-p $(WAF_POLICY_DIR)/dataguard-blocking.json -o $(WAF_POLICY_DIR)/dataguard-blocking.tgz
	test -s $(WAF_POLICY_DIR)/dataguard-blocking.tgz
	@echo "Compiling attack-signatures-blocking.tgz..."
	-docker run --rm -v $(SELF_DIR):$(SELF_DIR) $(NAP_COMPILER_IMAGE) \
		-p $(WAF_POLICY_DIR)/attack-signatures-blocking.json -o $(WAF_POLICY_DIR)/attack-signatures-blocking.tgz
	test -s $(WAF_POLICY_DIR)/attack-signatures-blocking.tgz
	@echo "Compiling logconf.tgz..."
	-docker run --rm -v $(SELF_DIR):$(SELF_DIR) $(NAP_COMPILER_IMAGE) \
		-l $(WAF_POLICY_DIR)/log-illegal.json -o $(WAF_POLICY_DIR)/logconf.tgz
	test -s $(WAF_POLICY_DIR)/logconf.tgz
	chmod o-w $(WAF_POLICY_DIR)
	@echo "WAF bundles compiled to $(WAF_POLICY_DIR)/"

.PHONY: test-waf
test-waf: PLUS_ENABLED=true
# The WAF suite also installs the PLM controller (f5-waf-policy-controller) from the nginx-stable
# helm repo and reuses REGISTRY_JWT_FILE to pull its images from private-registry.nginx.com.
test-waf: build-crossplane-image ## Runs the WAF tests on a kind cluster. Bundles must already be compiled (run compile-waf-bundles first).
	kind load docker-image nginx-crossplane:latest --name $(CLUSTER_NAME)
	go run github.com/onsi/ginkgo/v2/ginkgo --race --randomize-all --keep-going --fail-on-pending \
		--trace -r -v --buildvcs --force-newlines $(GITHUB_OUTPUT) \
		--label-filter "waf" $(GINKGO_FLAGS) ./suite -- \
		--gateway-api-version=$(GW_API_VERSION) --gateway-api-prev-version=$(GW_API_PREV_VERSION) \
		--image-tag=$(TAG) --version-under-test=$(NGF_VERSION) \
		--ngf-image-repo=$(PREFIX) --nginx-image-repo=$(NGINX_PLUS_PREFIX) --nginx-plus-image-repo=$(NGINX_PLUS_PREFIX) \
		--pull-policy=$(PULL_POLICY) --service-type=$(GW_SERVICE_TYPE) \
		--cluster-name=$(CLUSTER_NAME) --plus-enabled=$(PLUS_ENABLED) \
		--plus-license-file-name=$(PLUS_LICENSE_FILE) --plus-usage-endpoint=$(PLUS_USAGE_ENDPOINT) \
		--waf-enabled=true --nginx-image-jwt-file-name=$(REGISTRY_JWT_FILE) \
		$(if $(WAF_IMAGE_REGISTRY),--waf-image-registry=$(WAF_IMAGE_REGISTRY)) \
		$(if $(TEST_OUTDIR),--test-outdir=$(TEST_OUTDIR))

.PHONY: test-waf-gke
test-waf-gke: PLUS_ENABLED=true
test-waf-gke: GOARCH=amd64
# The WAF suite also installs the PLM controller (f5-waf-policy-controller) from the nginx-stable
# helm repo and reuses REGISTRY_JWT_FILE to pull its images from private-registry.nginx.com.
test-waf-gke: compile-waf-bundles check-for-plus-usage-endpoint build-crossplane-image ## Runs the WAF tests on a GKE cluster (amd64 only).
	./scripts/push-crossplane-image.sh
	go run github.com/onsi/ginkgo/v2/ginkgo --race --randomize-all --keep-going --fail-on-pending \
		--trace -r -v --buildvcs --force-newlines $(GITHUB_OUTPUT) \
		--label-filter "waf" $(GINKGO_FLAGS) ./suite -- \
		--gateway-api-version=$(GW_API_VERSION) --gateway-api-prev-version=$(GW_API_PREV_VERSION) \
		--image-tag=$(TAG) --version-under-test=$(NGF_VERSION) \
		--ngf-image-repo=$(PREFIX) --nginx-image-repo=$(NGINX_PLUS_PREFIX) --nginx-plus-image-repo=$(NGINX_PLUS_PREFIX) \
		--pull-policy=Always --service-type=LoadBalancer \
		--plus-enabled=$(PLUS_ENABLED) \
		--plus-license-file-name=$(PLUS_LICENSE_FILE) --plus-usage-endpoint=$(PLUS_USAGE_ENDPOINT) \
		--gke-project=$(GKE_PROJECT) \
		--waf-enabled=true --nginx-image-jwt-file-name=$(REGISTRY_JWT_FILE) \
		$(if $(WAF_IMAGE_REGISTRY),--waf-image-registry=$(WAF_IMAGE_REGISTRY)) \
		$(if $(TEST_OUTDIR),--test-outdir=$(TEST_OUTDIR))
