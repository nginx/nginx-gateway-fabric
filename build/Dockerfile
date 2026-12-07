# syntax=docker/dockerfile:1.29
ARG DOCKER_REGISTRY=docker.io
FROM ${DOCKER_REGISTRY}/library/golang:1.27 AS builder

WORKDIR /go/src/github.com/nginx/nginx-gateway-fabric

COPY go.mod go.sum /go/src/github.com/nginx/nginx-gateway-fabric/
RUN --mount=type=secret,id=goproxy,env=GOPROXY go mod download

COPY . /go/src/github.com/nginx/nginx-gateway-fabric
RUN make build

FROM ${DOCKER_REGISTRY}/library/golang:1.27 AS ca-certs-provider

FROM scratch AS common
# CA certs are needed for telemetry report so that NGF can verify the server's certificate.
COPY --from=ca-certs-provider --link /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
USER 101:1001
ARG BUILD_AGENT
ENV BUILD_AGENT=${BUILD_AGENT}
ENV BUILD_OS=alpine
ENTRYPOINT [ "/usr/bin/gateway" ]

FROM common AS container
COPY --chmod=0755 --from=builder /go/src/github.com/nginx/nginx-gateway-fabric/build/out/gateway /usr/bin/

FROM common AS local
COPY --chmod=0755 ./build/out/gateway /usr/bin/

FROM common AS goreleaser
ARG TARGETARCH
COPY --chmod=0755 dist/gateway_linux_$TARGETARCH*/gateway /usr/bin/
