# The service of viafrei-translator (the model server's image is
# models/Dockerfile).
#
#   docker build -t viafrei-translator-service:local .
#
#   build     compiles the static binary on the build platform for the target platform
#   runtime   distroless static, non-root: no shell, no package manager
#
# Every base image is pinned by digest; Dependabot proposes updates. No label
# org.opencontainers.image.source: it would link the private package to this
# public repository (docs/releasing.md).

FROM --platform=$BUILDPLATFORM mirror.gcr.io/library/golang:1.27.5-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG TARGETOS TARGETARCH
ARG VERSION=0.1.0-dev
ARG COMMIT=unknown
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-s -w -X github.com/mavrovde/viafrei-translator/internal/buildinfo.version=${VERSION} -X github.com/mavrovde/viafrei-translator/internal/buildinfo.commit=${COMMIT}" \
    -o /out/app ./cmd/viafrei-translator
# The texts of Go and of every module in the binary; stops when one is missing.
RUN --mount=type=cache,target=/go/pkg/mod scripts/go-licences.sh /out/app /out/licences

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab AS runtime
ARG VERSION=0.1.0-dev
ARG COMMIT=unknown
LABEL org.opencontainers.image.title="viafrei-translator-service" \
      org.opencontainers.image.description="Translates the German texts of ViaFrei's messages" \
      org.opencontainers.image.url="https://github.com/mavrovde/viafrei-translator" \
      org.opencontainers.image.documentation="https://github.com/mavrovde/viafrei-translator/blob/main/docs/container.md" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}"
COPY LICENSE NOTICE /licenses/
COPY --from=build /out/licences /licenses/modules
COPY --from=build /out/app /app
USER nonroot:nonroot
EXPOSE 8080 8082
HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=3 CMD ["/app", "healthcheck"]
ENTRYPOINT ["/app"]
CMD ["serve"]
