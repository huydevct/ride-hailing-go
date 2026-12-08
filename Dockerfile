# syntax=docker/dockerfile:1.7

# H3 is a C library (cgo), so the build needs a C toolchain and the runtime
# needs glibc: distroless/base rather than distroless/static.
FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o /out/app . \
 && mkdir -p /out/storage/logs /out/storage/framework /out/storage/app/public /out/storage/app/private /out/public

FROM gcr.io/distroless/base-debian12:nonroot
WORKDIR /app
COPY --from=build /out/app /app/app
COPY --from=build --chown=65532:65532 /out/storage /app/storage
COPY --from=build /out/public /app/public
ENV APP_ENV=production APP_DEBUG=false SERVER_HOST=0.0.0.0 SERVER_PORT=8000 LOG_CHANNEL=stderr
EXPOSE 8000 8080
USER 65532:65532
ENTRYPOINT ["/app/app"]
CMD ["serve"]
