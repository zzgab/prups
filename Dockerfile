# Stage 1: Build the static Linux amd64 binary
FROM golang:1.27-alpine AS builder

ARG VERSION=1.0.0

WORKDIR /src
COPY go.mod prune-backups.go ./

RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
  -trimpath \
  -ldflags="-s -w -X main.Version=${VERSION}" \
  -o /prups .

# Stage 2: Export-only stage containing just the binary
FROM scratch AS export
COPY --from=builder /prups /prups
