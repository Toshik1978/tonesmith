# syntax=docker/dockerfile:1
#
# The production image of ToneSmith: one static binary with the web app embedded, on a distroless base that
# has no shell and no package manager and runs as a non-root user.
#
#   task build:image                                              build for the local platform
#   docker buildx build --platform linux/amd64,linux/arm64 .      multi-architecture (the release workflow)
#
# The web and build stages run on the platform of the machine that builds ($BUILDPLATFORM); only the final Go compile
# targets $TARGETOS/$TARGETARCH, so a multi-architecture build cross-compiles instead of emulating.
# The image only builds: it runs no tests and no check that the generated code is current. CI (`task check`,
# `task test:e2e`) has run them on the commit that is tagged, and the release workflow smoke-tests what this builds.
# So each stage copies what it needs to build and nothing else.

# --- web: install and build the web app ---
FROM --platform=$BUILDPLATFORM node:26-trixie-slim AS web
WORKDIR /src/web

COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci

# web/ brings public/ with it, the icons and the web manifest that the build copies into the root of dist. The API
# types (src/api/schema.d.ts) are committed, so the build needs nothing of the repository outside web/.
COPY web/ ./
RUN npm run build

# --- build: compile the binary for the target platform ---
FROM --platform=$BUILDPLATFORM golang:1.27-trixie AS build
WORKDIR /src
ENV GOFLAGS=-buildvcs=false

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY cmd/ cmd/
COPY internal/ internal/
COPY web/embed.go web/embed.go
COPY --from=web /src/web/dist/ web/dist/

ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_TIME=unknown
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
	CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" \
	go build -trimpath \
	-ldflags "-X github.com/Toshik1978/tonesmith/internal/buildinfo.Version=${VERSION} \
	-X github.com/Toshik1978/tonesmith/internal/buildinfo.Commit=${COMMIT} \
	-X github.com/Toshik1978/tonesmith/internal/buildinfo.BuildTime=${BUILD_TIME}" \
	-o /out/tonesmith ./cmd/tonesmith

# --- final: the binary on a base without a shell or a package manager ---
FROM gcr.io/distroless/static-debian13:nonroot

ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_TIME=unknown
LABEL org.opencontainers.image.title="ToneSmith" \
	org.opencontainers.image.source="https://github.com/Toshik1978/tonesmith" \
	org.opencontainers.image.licenses="MIT" \
	org.opencontainers.image.version="${VERSION}" \
	org.opencontainers.image.revision="${COMMIT}" \
	org.opencontainers.image.created="${BUILD_TIME}"

COPY --from=build /out/tonesmith /tonesmith

# The image has no shell and no curl, so the probe is the binary itself, in exec form: it asks /healthz/live on
# TONESMITH_LISTEN_ADDR (:8080 by default) and loads the configuration of the service, from the same environment. The
# start period covers the migrations that a fresh start applies before the listener opens; probes that fail within it
# do not count.
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 CMD ["/tonesmith", "healthcheck"]

# The numeric id lets Kubernetes verify runAsNonRoot; 65532 is the distroless "nonroot" user.
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/tonesmith"]
CMD ["serve"]
