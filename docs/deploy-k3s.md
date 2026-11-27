# Running on k3s with Flux

[`deploy/k3s`](../deploy/k3s) is a Kustomize base Flux can reconcile (PK-47). It runs one `postkeepd` pod (`replicas: 1`, `strategy: Recreate`) so an upgrade removes the old pod before the new one starts, and the SQLite file is never opened by two processes. The database is a 1Gi `local-path` PVC mounted at `/data`. The pod listens on 8080, uses liveness `/healthz` and readiness `/readyz`, and asks for 50m CPU / 64Mi memory with limits of 500m / 256Mi. The Service is ClusterIP and carries `prometheus.io` scrape annotations for `/metrics`.

```sh
kubectl apply -k deploy/k3s
kubectl -n postkeep create secret generic postkeep-auth \
  --from-literal=username=admin \
  --from-literal=password='<your-password>'
# One key per webhook endpoint; the key name is the endpoint name.
# Read the value from a file so it stays out of shell history.
kubectl -n postkeep create secret generic postkeepd-webhook-secrets \
  --from-file=github=./github-webhook-secret
kubectl -n postkeep create secret docker-registry postkeep-registry \
  --docker-server=gitea.wellhoner.com \
  --docker-username='<gitea-user>' \
  --docker-password='<token-with-read:package>'
```

Both Secrets have to exist before the pod can start, and neither is committed to git. `POSTKEEP_AUTH_USERNAME` and `POSTKEEP_AUTH_PASSWORD` are taken from `postkeep-auth`. `postkeepd-webhook-secrets` is mounted read-only at `/etc/postkeepd/secrets`, and the `github` endpoint in [`deploy/k3s/postkeepd.yaml`](../deploy/k3s/postkeepd.yaml) reads its HMAC secret from `secret_file: /etc/postkeepd/secrets/github` (PK-95). To add an endpoint, add a key to the Secret and an endpoint with a matching `secret_file` to the config. postkeepd refuses to start if a password or webhook secret is empty, missing, or a placeholder (`change-me`, `changeme`, `replace-me`, `replaceme`, case-insensitive). Secret files are read once at startup, so after changing the Secret restart the pod (`kubectl -n postkeep rollout restart deployment/postkeepd`). The rendered ConfigMap name is hashed, so editing the config file changes the pod spec and Recreate rolls it.

An Ingress and a Prometheus ServiceMonitor live under [`deploy/k3s/optional`](../deploy/k3s/optional) and are not applied by the base. Add one to `resources` in [`deploy/k3s/kustomization.yaml`](../deploy/k3s/kustomization.yaml) when the cluster has a host, or the operator CRDs.

The image tag is `newTag` in [`deploy/k3s/kustomization.yaml`](../deploy/k3s/kustomization.yaml) (`gitea.wellhoner.com/stefan.wellhoner/postkeep:main` until the first versioned tag lands). [`deploy/flux`](../deploy/flux) is the GitOps path for an already-running Flux: it watches `deploy/k3s`, scans the Gitea registry, and commits a new `newTag` when a GoReleaser version tag (for example `1.2.3` from a `v1.2.3` git tag) appears. The floating `:main` tag and the commit-SHA tags from a push to `main` are not selected, and neither are the arch-specific `*-amd64` / `*-arm64` tags. `imagePullPolicy` is `IfNotPresent`, so a pod restart keeps the image the node already has until that tag changes.

Secrets are created on the cluster, not in git. `postkeep-git` (in `flux-system`) needs a Gitea token that can push to `main`. `postkeep-registry` is a docker-registry Secret that has to exist in two namespaces: `flux-system`, so ImageRepository can scan the private package, and `postkeep`, which the Deployment already names in `imagePullSecrets`. Apply the CRs once:

```sh
kubectl -n flux-system create secret generic postkeep-git \
  --from-literal=username='<gitea-user>' \
  --from-literal=password='<token-with-write-to-this-repo>'
kubectl -n flux-system create secret docker-registry postkeep-registry \
  --docker-server=gitea.wellhoner.com \
  --docker-username='<gitea-user>' \
  --docker-password='<token-with-read:package>'
kubectl -n postkeep create secret docker-registry postkeep-registry \
  --docker-server=gitea.wellhoner.com \
  --docker-username='<gitea-user>' \
  --docker-password='<token-with-read:package>'
kubectl apply -k deploy/flux
```

The Flux git user has to be allowed to push to `main` (the branch is otherwise protected). After that, publishing a `v*` tag is enough for the new image to roll; no manual `kubectl` is required. The `postkeep-data` PVC and the `postkeep` Namespace are annotated `kustomize.toolkit.fluxcd.io/prune: disabled`, so a prune of the workload Kustomization does not delete the SQLite volume.

