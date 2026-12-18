# Build context: nx/thinkspace-monorepo/ root directory
FROM node:22-bookworm-slim AS builder

WORKDIR /src
COPY package.json package-lock.json nx.json tsconfig.base.json ./
RUN npm ci --ignore-scripts

COPY libs/llm-plugin/ ./libs/llm-plugin/
COPY apps/llm-plugins/typescript/ ./apps/llm-plugins/typescript/

RUN npx nx build llm-plugins-typescript --configuration=production

FROM node:22-bookworm-slim

RUN useradd --uid 10001 --create-home --shell /bin/bash thinkspace \
    && mkdir -p /workspace /opt/ts-plugin /opt/ts-toolchain /home/thinkspace/.npm \
    && chown -R thinkspace:thinkspace /workspace /opt/ts-plugin /opt/ts-toolchain /home/thinkspace

# Pre-bake TypeScript, Vitest, Prettier, and Node types so isolated candidate sandboxes
# under /workspace/.sandboxes/... verify offline in milliseconds via upward node_modules resolution.
WORKDIR /opt/ts-toolchain
RUN npm init -y > /dev/null \
    && npm install --no-audit --no-fund typescript vitest prettier @types/node \
    && ln -s /opt/ts-toolchain/node_modules /node_modules \
    && chown -R thinkspace:thinkspace /opt/ts-toolchain

WORKDIR /opt/ts-plugin
COPY --from=builder /src/dist/apps/llm-plugins/typescript/ ./
RUN ln -s /opt/ts-toolchain/node_modules /opt/ts-plugin/node_modules

ENV NODE_PATH=/opt/ts-toolchain/node_modules
ENV THINKSPACE_AUTO_REGISTER=false

USER thinkspace
WORKDIR /workspace
EXPOSE 50052

ENTRYPOINT ["node", "/opt/ts-plugin/main.mjs", "-port", "50052", "-workspace", "/workspace"]