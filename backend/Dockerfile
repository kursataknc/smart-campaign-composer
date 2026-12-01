# syntax=docker/dockerfile:1
FROM golang:1.27-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Builds every cmd/* binary (seed, mockprovider; server arrives in a later phase).
RUN CGO_ENABLED=0 go build -trimpath -o /out/ ./cmd/...

FROM alpine:3.22
RUN adduser -D -u 10001 app
COPY --from=builder /out/ /usr/local/bin/
USER app
