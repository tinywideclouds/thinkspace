# syntax=docker/dockerfile:1
# Build context: nx/thinkspace-monorepo/

FROM node:24-bookworm-slim AS builder

WORKDIR /monorepo

COPY package.json package-lock.json* pnpm-lock.yaml* ./
RUN if [ -f pnpm-lock.yaml ]; then \
      corepack enable && pnpm install --frozen-lockfile; \
    elif [ -f package-lock.json ]; then \
      npm ci --no-audit --no-fund; \
    else \
      npm install --no-audit --no-fund; \
    fi

COPY nx.json tsconfig.base.json eslint.config.mjs vitest.config.mts ./
COPY libs/llm-plugin/ ./libs/llm-plugin/
COPY apps/llm-plugins/typescript/ ./apps/llm-plugins/typescript/

ENV NX_DAEMON=false
RUN npx nx build llm-plugins-typescript --configuration=production

FROM node:24-bookworm-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends git ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && npm install -g --no-audit --no-fund \
      typescript@6.0.3 \
      prettier@3.8.1 \
      vitest@4.1.0 \
    && npm cache clean --force \
    && useradd --uid 10001 --create-home --shell /bin/bash thinkspace \
    && mkdir -p /workspace /home/thinkspace/.npm /home/thinkspace/.cache/nx \
    && chown -R thinkspace:thinkspace /workspace /home/thinkspace

COPY --from=builder /monorepo/dist/apps/llm-plugins/typescript/ /opt/thinkspace/typescript-plugin/

ENV NODE_ENV=production
ENV NODE_PATH=/usr/local/lib/node_modules
ENV NX_DAEMON=false
ENV NX_CACHE_DIRECTORY=/home/thinkspace/.cache/nx

USER thinkspace
WORKDIR /workspace
EXPOSE 50052

ENTRYPOINT ["node", "/opt/thinkspace/typescript-plugin/main.mjs", "-port", "50052", "-workspace", "/workspace"]