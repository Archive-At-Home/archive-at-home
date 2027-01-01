# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1.25-alpine AS builder

ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION=dev

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath \
    -ldflags="-s -w -X github.com/Archive-At-Home/archive-at-home/node/internal/version.Version=${VERSION}" \
    -o /out/archive-at-home-node ./cmd/node

FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata \
    && mkdir -p /data /config

COPY --from=builder /out/archive-at-home-node /node
COPY config.yaml.example /config.yaml.example

WORKDIR /
VOLUME ["/data"]
EXPOSE 8090
ENTRYPOINT ["/node"]
