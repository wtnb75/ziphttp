FROM scratch
ARG EXT=
COPY --chmod=755 ziphttp${EXT} /ziphttp
USER 65534:65534
ENTRYPOINT ["/ziphttp"]
