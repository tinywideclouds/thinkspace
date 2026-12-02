# Build context: go/ directory (containing go.work, api/, and fs/)
# Keeps golang:1.27-bookworm toolchain + gcc so `go test -race ./...` works inside candidate sandboxes.
FROM golang:1.27-bookworm AS builder

WORKDIR /src
COPY go.work ./
COPY api/ ./api/
COPY fs/ ./fs/

WORKDIR /src/fs
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -o /out/golang-plugin ./cmd/golang-plugin

FROM golang:1.27-bookworm

RUN useradd --uid 10001 --create-home --shell /bin/bash thinkspace \
    && mkdir -p /workspace /go/pkg/mod /home/thinkspace/.cache/go-build \
    && chown -R thinkspace:thinkspace /workspace /go /home/thinkspace

COPY --from=builder /out/golang-plugin /usr/local/bin/golang-plugin

ENV GOPATH=/go
ENV GOCACHE=/home/thinkspace/.cache/go-build

USER thinkspace
WORKDIR /workspace
EXPOSE 50052

ENTRYPOINT ["/usr/local/bin/golang-plugin", "-port", "50052", "-workspace", "/workspace"]