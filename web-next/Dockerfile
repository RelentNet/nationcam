# Stage 1: Build the SSR bundle
FROM node:24-alpine AS build

WORKDIR /app

COPY package.json package-lock.json ./
RUN npm ci

COPY . .

# Build-time env vars (passed via docker-compose build args). Sign-in runs in
# the browser, so its config is baked into the client bundle. The API base URL
# is NOT baked in — it is read from `API_URL` at runtime, so the same image
# works in any environment.
#
# Sign-in provider (any OIDC provider; see src/lib/authConfig.ts). With
# VITE_AUTH_AUTHORITY empty the build targets Logto from the three
# VITE_LOGTO_* values, as it always has.
ARG VITE_AUTH_AUTHORITY=""
ARG VITE_AUTH_CLIENT_ID=""
ARG VITE_AUTH_SCOPES=""
ARG VITE_AUTH_RESOURCE=""
ARG VITE_AUTH_ADMIN_CLAIM=""
ARG VITE_AUTH_ADMIN_VALUE=""
ARG VITE_AUTH_ACCOUNT_URL=""
ARG VITE_LOGTO_ENDPOINT=""
ARG VITE_LOGTO_APP_ID=""
ARG VITE_LOGTO_API_RESOURCE=""
ARG VITE_SENTRY_DSN=""
ARG SOURCE_COMMIT=""
ARG SENTRY_RELEASE=""
ENV VITE_SENTRY_RELEASE=$SENTRY_RELEASE VITE_SOURCE_COMMIT=$SOURCE_COMMIT
# Admin Ops tab links & Umami analytics (src/lib/adminOps.ts, src/lib/analytics.tsx); empty = built-in defaults.
ARG VITE_COMMAND_URL=""
ARG VITE_ERRORS_URL=""
ARG VITE_ANALYTICS_URL=""
ARG VITE_UMAMI_WEBSITE_ID=""

RUN echo "Building with VITE_AUTH_AUTHORITY=$VITE_AUTH_AUTHORITY VITE_LOGTO_ENDPOINT=$VITE_LOGTO_ENDPOINT" && \
    npm run build

# Stage 2: Run the Nitro server output
FROM node:24-alpine

WORKDIR /app

ENV NODE_ENV=production
ENV PORT=3000

# Nitro bundles its dependencies into .output, so no node_modules are needed.
COPY --from=build /app/.output ./.output

EXPOSE 3000

CMD ["node", ".output/server/index.mjs"]
