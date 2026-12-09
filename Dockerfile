# Multi-stage build: the golang builder compiles the five binaries with CGO off and cache mounts.
# Final stage is distroless non-root with the static binaries and seed/.
# One image; compose picks the binary with command.
