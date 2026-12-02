# Build context: go/ directory (containing go.work, api/, and fs/)
FROM golang:1.27-bookworm AS builder

WORKDIR /src
COPY go.work ./
COPY api/ ./api/
COPY fs/ ./fs/

WORKDIR /src/fs
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -o /out/workbench-server ./cmd/workbench-server

FROM debian:bookworm-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends git ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --uid 10001 --create-home --shell /bin/bash thinkspace \
    && mkdir -p /workspace \
    && chown -R thinkspace:thinkspace /workspace

COPY --from=builder /out/workbench-server /usr/local/bin/workbench-server

USER thinkspace
WORKDIR /workspace
EXPOSE 50051

ENTRYPOINT ["/usr/local/bin/workbench-server", "-port", "50051", "-workspace", "/workspace"]