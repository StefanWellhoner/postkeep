# Container image

The [Dockerfile](../Dockerfile) packages the pre-built static `postkeepd` binary on `gcr.io/distroless/static-debian12:nonroot`. It runs as uid 65532 (`nonroot`), listens on 8080, and stores the SQLite database on a `/data` volume (`POSTKEEP_DB=/data/postkeep.db`). There is no Go or Node build stage — the UI is already embedded in the binary. The binary it packages is built with `-tags postgres` (`make build-linux`, GoReleaser), so the image runs on SQLite or Postgres; `postkeepd -version` inside it prints `drivers: sqlite, postgres`.

```sh
make build-linux
docker buildx build --platform linux/arm64,linux/amd64 -t postkeep:local .
# or: make image
```

That command verifies both architectures build; it does not load a multi-arch image into the local Docker daemon and it does not push. To run the host-arch image, add `--load` and a single `--platform`, then mount a config file (required; `postkeepd` will not start without one) and a data volume:

```sh
docker buildx build --platform linux/amd64 --load -t postkeep:local .
docker run --rm -p 8080:8080 \
  -v "$PWD/postkeepd.yaml:/etc/postkeepd/postkeepd.yaml:ro" \
  -v postkeep-data:/data \
  postkeep:local
```

The default command is `-config /etc/postkeepd/postkeepd.yaml`. Override with `-config` or `POSTKEEP_CONFIG`. GoReleaser (`make release-snapshot`) builds the same image per architecture as `postkeep:<version>-amd64` and `postkeep:<version>-arm64`.

