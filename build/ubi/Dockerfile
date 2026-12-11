# syntax=docker/dockerfile:1.29
ARG DOCKER_REGISTRY=docker.io

FROM ${DOCKER_REGISTRY}/library/golang:1.27 AS builder

WORKDIR /go/src/github.com/nginx/nginx-gateway-fabric

COPY go.mod go.sum /go/src/github.com/nginx/nginx-gateway-fabric/
RUN --mount=type=secret,id=goproxy,env=GOPROXY go mod download

COPY . /go/src/github.com/nginx/nginx-gateway-fabric
RUN make build

FROM ${DOCKER_REGISTRY}/library/golang:1.27 AS ca-certs-provider

FROM ${DOCKER_REGISTRY}/redhat/ubi10-minimal:10.3-1794499233@sha256:fb2f7f857cc60d88e3fad19da505083a682ca4569d7b55a61f64aaa43641f741 AS ngf-ubi-minimal

ARG F5_REPO_HOST
ARG F5_UBI_REPO

RUN --mount=type=bind,source=build/scripts/f5-repo.sh,target=/tmp/f5-repo.sh \
    --mount=type=secret,id=f5-repo-user,env=F5_REPO_USER,required=false \
    --mount=type=secret,id=f5-repo-token,env=F5_REPO_TOKEN,required=false \
    /tmp/f5-repo.sh setup \
    && microdnf -y update glib2 openssl-libs krb5-libs rpm rpm-libs && microdnf clean all \
    && /tmp/f5-repo.sh restore

# CA certs are needed for telemetry report so that NGF can verify the server's certificate.
COPY --from=ca-certs-provider --link /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
USER 101:1001
ARG BUILD_AGENT
ENV BUILD_AGENT=${BUILD_AGENT}
ENV BUILD_OS=ubi

LABEL name="F5 NGINX Gateway Fabric NGINX Plus" \
	maintainer="kubernetes@nginx.com" \
	vendor="F5 NGINX" \
	summary="NGINX Gateway Fabric" \
	description="NGINX Gateway Fabric provides an implementation for the Gateway API using NGINX as the data plane." \
	org.nginx.ngf.image.build.agent="${BUILD_AGENT}" \
	io.k8s.description="NGINX Gateway Fabric provides an implementation for the Gateway API using NGINX as the data plane." \
	io.openshift.tags="nginx,gateway,kubernetes,openshift"

COPY --link --chown=101:1001 LICENSE /licenses/

ENTRYPOINT [ "/usr/bin/gateway" ]

FROM ngf-ubi-minimal AS container
COPY --chmod=0755 --from=builder /go/src/github.com/nginxinc/nginx-gateway-fabric/build/out/gateway /usr/bin/gateway

FROM ngf-ubi-minimal AS local
COPY --chmod=0755 ./build/out/gateway /usr/bin/gateway

FROM ngf-ubi-minimal AS goreleaser
ARG TARGETARCH
COPY --chmod=0755 dist/gateway_linux_$TARGETARCH*/gateway /usr/bin/gateway
