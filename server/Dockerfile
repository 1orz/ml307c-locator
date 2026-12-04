# Backend build — single static binary, run in any mode via the --mode flag.
# Builds on the native arch and cross-compiles to the target arch (fast, no QEMU).
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /locsrv ./cmd/locsrv

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata && adduser -D -u 10001 app
USER app
COPY --from=build /locsrv /usr/local/bin/locsrv
ENTRYPOINT ["locsrv"]
CMD ["--mode", "api"]
