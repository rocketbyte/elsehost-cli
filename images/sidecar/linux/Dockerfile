# Use an Alpine-based Go builder.
FROM golang:1.26.2-alpine3.23 AS builder

# Disable cgo in order to match the behavior of our release binaries (and to
# avoid the need for gcc on certain architectures).
ENV CGO_ENABLED=0

# Copy the Mutagen source code into the container and set the code directory as
# our default working location.
RUN ["mkdir", "/mutagen"]
COPY ["go.mod", "go.sum", "/mutagen/"]
COPY ["cmd", "/mutagen/cmd/"]
COPY ["pkg", "/mutagen/pkg/"]
WORKDIR /mutagen

# Build the sidecar entry point and agent binaries.
RUN ["go", "build", "-tags", "mutagensidecar", "./cmd/offload-sidecar"]
RUN ["go", "build", "-o", "offload-agent-mit", "-tags", "mutagenagent", "./cmd/offload-agent"]


# Switch to a vanilla Alpine base for the final image.
FROM alpine:3.23 AS base

# Copy the sidecar entry point from the builder.
COPY --from=builder ["/mutagen/offload-sidecar", "/usr/bin/offload-sidecar"]

# Create the parent directory for volume mount points.
RUN ["mkdir", "/volumes"]

# Add an indicator that this is a Mutagen sidecar container.
ENV MUTAGEN_SIDECAR=1

# Set the image entry point.
ENTRYPOINT ["offload-sidecar"]


# Define the MIT sidecar image.
FROM base AS mit

# Copy the MIT agent from the builder and use its installation mechanism to move
# it to the correct location.
COPY --from=builder ["/mutagen/offload-agent-mit", "/offload-agent"]
RUN ["/offload-agent", "install"]

