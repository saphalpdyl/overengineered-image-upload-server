# syntax=docker/dockerfile:1.7
# One Dockerfile for every service: --build-arg SERVICE=<name>
ARG GO_VERSION=1.26

FROM golang:${GO_VERSION} AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-trimpath
# Module manifests first for layer caching.
COPY go.work go.work.sum ./
COPY gen/go.mod gen/go.sum gen/
COPY pkg/go.mod pkg/go.sum pkg/
COPY services/gateway/go.mod services/gateway/go.sum services/gateway/
COPY services/catalog/go.mod services/catalog/go.sum services/catalog/
COPY services/blobstore/go.mod services/blobstore/go.sum services/blobstore/
COPY services/processor/go.mod services/processor/go.sum services/processor/
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG SERVICE
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    test -n "${SERVICE}" && \
    go build -ldflags "-s -w -X main.version=${VERSION}" -o /out/app ./services/${SERVICE}/cmd/${SERVICE}

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/app /app
USER nonroot:nonroot
EXPOSE 8080 9090
ENTRYPOINT ["/app"]
