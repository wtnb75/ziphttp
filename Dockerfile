# The staging directory keeps the mode of its child /tmp: COPY creates the
# destination directory itself as 0755 and ignores the sticky bit.
FROM --platform=$BUILDPLATFORM alpine AS builder
RUN mkdir -p /staging/tmp && chmod 1777 /staging/tmp

FROM scratch
ARG EXT=
COPY --chmod=755 ziphttp${EXT} /ziphttp
COPY --from=builder /staging/ /
USER 65534:65534
ENTRYPOINT ["/ziphttp"]
