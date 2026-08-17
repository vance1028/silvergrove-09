# syntax=docker/dockerfile:1

# ---- builder: cross-compiles for the target arch on the native build platform
FROM --platform=$BUILDPLATFORM golang:1.26 AS builder
ARG TARGETOS=linux
ARG TARGETARCH
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server

# ---- runtime: minimal image with only the compiled binary
FROM alpine:3.20
RUN addgroup -S app && adduser -S app -G app \
 && mkdir -p /var/lib/shipping-dispatch \
 && chown -R app:app /var/lib/shipping-dispatch
COPY --from=builder /out/server /usr/local/bin/server
USER app
EXPOSE 49332
ENV PORT=49332 \
    DATA_FILE=/var/lib/shipping-dispatch/state.json
ENTRYPOINT ["/usr/local/bin/server"]
