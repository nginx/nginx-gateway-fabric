# syntax=docker/dockerfile:1.29
ARG DOCKER_REGISTRY=docker.io

FROM --platform=$BUILDPLATFORM ${DOCKER_REGISTRY}/library/golang:1.27 AS builder
ARG TARGETARCH
ARG TARGETOS

WORKDIR /workspace

ARG HELM_OPERATOR_COMMIT=299157a814e674f8f40d1b91ee77d64a90e850de
# Fetch the release tags along with the commit so Go stamps the binary with a real
# version (v1.42.x). A tagless shallow fetch stamps v0.0.0-..., which scanners
# flag as vulnerable to GO-2025-3852 (fixed in v0.15.2).
RUN git init . && \
    git remote add origin https://github.com/operator-framework/operator-sdk.git && \
    git fetch --filter=tree:0 origin ${HELM_OPERATOR_COMMIT} 'refs/tags/v1.*:refs/tags/v1.*' && \
    git checkout ${HELM_OPERATOR_COMMIT}
# Upstream lags on dependency updates, so bump the modules that carry fixed CVEs.
# Drop entries once upstream catches up.
RUN --mount=type=secret,id=goproxy,env=GOPROXY go get \
        github.com/containerd/containerd@v1.7.36 \
        github.com/google/cel-go@v0.30.0 \
        github.com/klauspost/compress@v1.20.2 \
        go.opentelemetry.io/otel@v1.47.0 \
        go.opentelemetry.io/otel/sdk@v1.47.0 \
        go.opentelemetry.io/otel/exporters/otlp/otlptrace@v1.47.0 \
        go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc@v1.47.0 \
        golang.org/x/crypto@v0.58.0 \
        golang.org/x/net@v0.62.0 \
        golang.org/x/text@v0.44.0 \
        google.golang.org/grpc@v1.85.0 \
        helm.sh/helm/v3@v3.20.2 \
        oras.land/oras-go/v2@v2.6.2 && \
    go mod tidy
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH make build/helm-operator

FROM ${DOCKER_REGISTRY}/redhat/ubi10-minimal:10.3-1794499233@sha256:fb2f7f857cc60d88e3fad19da505083a682ca4569d7b55a61f64aaa43641f741

ARG F5_REPO_HOST
ARG F5_UBI_REPO

# Update system packages to fix vulnerabilities
USER root
RUN --mount=type=bind,source=build/scripts/f5-repo.sh,target=/tmp/f5-repo.sh \
    --mount=type=secret,id=f5-repo-user,env=F5_REPO_USER,required=false \
    --mount=type=secret,id=f5-repo-token,env=F5_REPO_TOKEN,required=false \
    /tmp/f5-repo.sh setup \
    && microdnf update -y --refresh --nobest && microdnf clean all \
    && /tmp/f5-repo.sh restore

ENV HOME=/opt/helm \
    USER_NAME=helm \
    USER_UID=1001

RUN echo "${USER_NAME}:x:${USER_UID}:0:${USER_NAME} user:${HOME}:/sbin/nologin" >> /etc/passwd

WORKDIR ${HOME}
USER ${USER_UID}

COPY --from=builder /workspace/build/helm-operator /usr/local/bin/helm-operator

COPY LICENSE /licenses/LICENSE

LABEL name="nginx-gateway-fabric-operator" \
      maintainer="kubernetes@nginx.com" \
      vendor="F5 NGINX" \
      version="edge" \
      release="1" \
      summary="NGINX Gateway Fabric Operator" \
      description="Helm-based operator for NGINX Gateway Fabric"

COPY operators/watches.yaml ${HOME}/watches.yaml
COPY charts ${HOME}/helm-charts
COPY config ${HOME}/config

ENTRYPOINT ["/usr/local/bin/helm-operator", "run", "--watches-file=./watches.yaml"]
