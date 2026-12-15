# ── Build stage ──────────────────────────────────────────────────
FROM golang:1.26-alpine AS builder

RUN apk add --no-cache git ca-certificates

WORKDIR /src

# Cache module downloads.
COPY go.mod go.sum ./
RUN go mod download

# Copy source and build.
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /bin/server ./cmd/server

# ── Runtime stage ────────────────────────────────────────────────
FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata ffmpeg

COPY --from=builder /bin/server /bin/server

# Separate names keep blank Compose overrides from erasing the image defaults.
ARG SENTRY_RELEASE
ARG SOURCE_COMMIT
ENV BUILD_SENTRY_RELEASE=$SENTRY_RELEASE BUILD_SOURCE_COMMIT=$SOURCE_COMMIT

EXPOSE 8080

ENTRYPOINT ["/bin/server"]
