# syntax=docker/dockerfile:1
# Ronda's image: ronda-web (dashboard and worker), ronda-ingest and the dashboard's assets.
# Build from the repository root (the Go workspace joins three modules):
#   docker build -f deploy/Dockerfile --build-arg VERSION=$(git rev-parse --short HEAD) -t ronda .

# --- Dashboard assets --------------------------------------------------------------------------
FROM node:22.24.0-bookworm-slim@sha256:bb1bfa8eeb0ecbb463fc52f1b689d147b73f53cc57ab6cf0d22eb27504e27070 AS assets
WORKDIR /src/apps/web
COPY apps/web/package.json apps/web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY apps/web/ ./
RUN npm run build

# --- Go binaries -------------------------------------------------------------------------------
FROM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-trimpath
COPY go.work go.work.sum ./
COPY apps/web/go.mod apps/web/go.sum apps/web/
COPY apps/ingest/go.mod apps/ingest/go.sum apps/ingest/
COPY pkg/telemetry/go.mod pkg/telemetry/
RUN cd apps/web && go mod download && cd ../ingest && go mod download
COPY apps/web/ apps/web/
COPY apps/ingest/ apps/ingest/
COPY pkg/telemetry/ pkg/telemetry/
ARG VERSION=dev
RUN go build -ldflags "-s -w -X app/support/version.Version=${VERSION}" -o /out/ronda-web app \
 && go build -ldflags "-s -w -X main.version=${VERSION}" -o /out/ronda-ingest ronda/ingest/cmd/ingest
# The dashboard reads public/ next to its working directory and may write to storage/.
RUN mkdir -p /out/app/storage

# --- Runtime: no shell, no package manager, user nonroot (65532) -------------------------------
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
ARG VERSION=dev
LABEL org.opencontainers.image.title="Ronda" org.opencontainers.image.version="${VERSION}"
WORKDIR /app
COPY --from=build /out/ronda-web /out/ronda-ingest /usr/local/bin/
COPY --from=build --chown=nonroot:nonroot /out/app/storage /app/storage
COPY --from=assets /src/apps/web/public/build /app/public/build
COPY --from=assets /src/apps/web/public/favicon.ico /src/apps/web/public/favicon.svg /app/public/
USER nonroot
EXPOSE 8080 8090
CMD ["ronda-web", "ronda:web"]
