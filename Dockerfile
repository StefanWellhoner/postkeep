# postkeepd runtime image (PK-48).
# Packages a pre-built CGO_ENABLED=0 static binary on distroless/static.
# There is no Go or Node build stage: the UI is already embedded in the binary.
#
# Local / CI (after `make build-linux`):
#   docker buildx build --platform linux/arm64,linux/amd64 .
#
# GoReleaser copies the just-built binary into the context as `postkeepd`
# and passes --build-arg BIN=postkeepd.
FROM gcr.io/distroless/static-debian12:nonroot

ARG TARGETARCH
ARG BIN=bin/postkeepd-linux-${TARGETARCH}

COPY --chown=nonroot:nonroot ${BIN} /postkeepd
COPY --chown=nonroot:nonroot docker/data/.keep /data/.keep

USER nonroot:nonroot
WORKDIR /data
VOLUME ["/data"]
EXPOSE 8080

# SQLite lives on the /data volume. A config file is still required
# (mount one at the default path, or override with -config / POSTKEEP_CONFIG).
ENV POSTKEEP_DB=/data/postkeep.db
ENTRYPOINT ["/postkeepd"]
CMD ["-config", "/etc/postkeepd/postkeepd.yaml"]
