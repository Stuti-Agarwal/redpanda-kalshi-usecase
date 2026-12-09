# Multi-stage build: the golang builder compiles the five binaries with CGO off.
# Final stage is distroless non-root with the static binaries and seed/.
# One image; compose picks the binary with command.

FROM golang:1.27 AS build
WORKDIR /src
# Dependencies first, so a code change does not download them again.
# No BuildKit cache mounts: the build must also work with the classic builder.
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/...

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/ /app/
COPY seed /app/seed
USER nonroot:nonroot
