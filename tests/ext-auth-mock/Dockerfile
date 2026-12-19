# syntax=docker/dockerfile:1.29
FROM golang:1.27-alpine AS builder

WORKDIR /build
ARG DIR=tests/ext-auth-mock

COPY ${DIR}/go.mod .
RUN go mod download

COPY ${DIR}/main.go .
RUN CGO_ENABLED=0 go build -o ext-auth-mock

FROM alpine

COPY --from=builder /build/ext-auth-mock /usr/bin/ext-auth-mock

USER 101:1001

ENTRYPOINT ["/usr/bin/ext-auth-mock"]
