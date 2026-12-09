# syntax=docker/dockerfile:1

# The build stages run on the build host and cross-compile to the target
# platform, so an arm64 host does not produce an amd64 binary (or vice versa).

# Stage 1: build the SPA.
FROM --platform=$BUILDPLATFORM node:26-alpine AS web
WORKDIR /web
COPY web/package*.json ./
RUN --mount=type=cache,target=/root/.npm \
    npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# Stage 2: build the Go binary with the SPA embedded.
FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine AS builder
WORKDIR /build

COPY go.mod go.sum ./
RUN go mod download

COPY . .
COPY --from=web /web/dist ./web/dist

# BuildKit provides the target platform; an empty value falls back to the
# builder's own platform.
ARG TARGETOS
ARG TARGETARCH

RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /build/server ./cmd/api

# Stage 3: a minimal runtime image.
FROM gcr.io/distroless/static-debian13:nonroot

COPY --from=builder /build/server /server
COPY config.docker.toml /config.toml

ENV FULLSTACK_CONFIG=/config.toml

EXPOSE 8080

USER nonroot:nonroot

ENTRYPOINT ["/server"]
