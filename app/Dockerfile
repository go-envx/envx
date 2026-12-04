# Minimal binary-donor image for envx.
#
# This image is a `scratch` base containing ONLY the statically linked envx
# binary — no shell, no libc, no CA certificates. It exists so other Dockerfiles
# can copy the binary out of it in a build stage, instead of downloading and
# verifying a release archive themselves:
#
#   COPY --from=ghcr.io/go-envx/envx:2.0.0 /envx /usr/local/bin/envx
#
# Release-draft.yaml builds the Linux binaries via GoReleaser, and
# release-published.yaml extracts the verified release binaries per platform
# into the build context. Do NOT add a build stage here — that would rebuild
# the binaries already verified in the draft release.
FROM scratch

# Predefined buildx build arg (e.g. "linux/amd64"). It selects which prebuilt
# binary to copy from the build context, which GoReleaser lays out per platform.
ARG TARGETPLATFORM

COPY $TARGETPLATFORM/envx /envx

ENTRYPOINT ["/envx"]
