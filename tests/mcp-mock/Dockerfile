# syntax=docker/dockerfile:1.29
FROM golang:1.27-alpine AS builder

WORKDIR /build
ARG DIR=tests/mcp-mock

COPY ${DIR}/go.mod .
COPY ${DIR}/main.go .
RUN CGO_ENABLED=0 go build -o mcp-mock

FROM alpine

COPY --from=builder /build/mcp-mock /usr/bin/mcp-mock

USER 101:1001

ENTRYPOINT ["/usr/bin/mcp-mock"]
