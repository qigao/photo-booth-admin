FROM node:22-bookworm-slim AS build
WORKDIR /app

COPY package.json package-lock.json ./
RUN npm ci --ignore-scripts

COPY babel.config.js tsconfig.json unocss.config.ts ./
COPY check-artifacts.mjs ./
COPY scripts ./scripts
COPY config ./config
COPY src ./src
COPY test ./test

ARG FRAME_MINIAPP_API_ORIGIN
ENV FRAME_MINIAPP_API_ORIGIN=$FRAME_MINIAPP_API_ORIGIN

RUN npm run typecheck \
    && npm test \
    && npm run build:weapp \
    && npm run build:alipay \
    && npm run artifact-check

FROM nginx:1.29-alpine
COPY --from=build /app/dist /usr/share/nginx/html
COPY nginx.conf /etc/nginx/conf.d/default.conf
EXPOSE 80
HEALTHCHECK --interval=30s --timeout=5s --retries=3 --start-period=5s \
  CMD wget -qO- http://127.0.0.1/health | grep -qx ok
