package k3s

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// webhookSecretDir is where deployment.yaml mounts the
// postkeepd-webhook-secrets Secret (PK-95).
const webhookSecretDir = "/etc/postkeepd/secrets"

func TestK3sManifests(t *testing.T) {
	kust := loadYAML(t, "kustomization.yaml")
	resources := stringList(t, kust["resources"])
	for _, want := range []string{"namespace.yaml", "pvc.yaml", "deployment.yaml", "service.yaml"} {
		if !contains(resources, want) {
			t.Errorf("kustomization resources missing %s: %v", want, resources)
		}
	}
	for _, skip := range []string{"optional/ingress.yaml", "optional/servicemonitor.yaml"} {
		if contains(resources, skip) {
			t.Errorf("kustomization applies optional %s by default", skip)
		}
	}
	if got := str(t, kust["namespace"]); got != "postkeep" {
		t.Errorf("namespace = %q", got)
	}

	images := slice(t, kust["images"])
	if len(images) != 1 {
		t.Fatalf("images = %d entries", len(images))
	}
	image := object(t, images[0])
	if got := str(t, image["name"]); got != "gitea.wellhoner.com/stefan.wellhoner/postkeep" {
		t.Errorf("image name = %q", got)
	}
	if got := str(t, image["newTag"]); got != "main" {
		t.Errorf("image newTag = %q", got)
	}

	rawKust, err := os.ReadFile("kustomization.yaml")
	if err != nil {
		t.Fatalf("read kustomization.yaml: %v", err)
	}
	if !strings.Contains(string(rawKust), `{"$imagepolicy": "flux-system:postkeep:tag"}`) {
		t.Error("kustomization.yaml is missing the Flux image policy marker on newTag")
	}
	if contains(resources, "../flux") || strings.Contains(string(rawKust), "imageupdateautomation") {
		t.Error("k3s base must not apply the Flux CRs")
	}

	gens := slice(t, kust["configMapGenerator"])
	if len(gens) != 1 || str(t, object(t, gens[0])["name"]) != "postkeep-config" {
		t.Fatalf("configMapGenerator = %#v", gens)
	}

	deploy := loadYAML(t, "deployment.yaml")
	if str(t, deploy["kind"]) != "Deployment" {
		t.Fatalf("kind = %v", deploy["kind"])
	}
	spec := object(t, deploy["spec"])
	if n := integer(t, spec["replicas"]); n != 1 {
		t.Errorf("replicas = %d", n)
	}
	strategy := object(t, spec["strategy"])
	if got := str(t, strategy["type"]); got != "Recreate" {
		t.Errorf("strategy = %q", got)
	}
	if _, ok := strategy["rollingUpdate"]; ok {
		t.Error("Recreate strategy also sets rollingUpdate")
	}

	tmpl := object(t, object(t, spec["template"])["spec"])
	if tmpl["automountServiceAccountToken"] != false {
		t.Errorf("automountServiceAccountToken = %#v", tmpl["automountServiceAccountToken"])
	}
	podSec := object(t, tmpl["securityContext"])
	if podSec["runAsNonRoot"] != true {
		t.Error("runAsNonRoot is not true")
	}
	if integer(t, podSec["runAsUser"]) != 65532 || integer(t, podSec["fsGroup"]) != 65532 {
		t.Errorf("pod securityContext = %#v", podSec)
	}

	containers := slice(t, tmpl["containers"])
	if len(containers) != 1 {
		t.Fatalf("containers = %d", len(containers))
	}
	ctr := object(t, containers[0])
	if got := str(t, ctr["image"]); !strings.HasPrefix(got, "gitea.wellhoner.com/stefan.wellhoner/postkeep:") {
		t.Errorf("container image = %q", got)
	}
	if got := str(t, ctr["imagePullPolicy"]); got != "IfNotPresent" {
		t.Errorf("imagePullPolicy = %q", got)
	}
	pullSecrets := slice(t, tmpl["imagePullSecrets"])
	if len(pullSecrets) != 1 || str(t, object(t, pullSecrets[0])["name"]) != "postkeep-registry" {
		t.Errorf("imagePullSecrets = %#v", pullSecrets)
	}

	env := map[string]any{}
	for _, item := range slice(t, ctr["env"]) {
		e := object(t, item)
		env[str(t, e["name"])] = e
	}
	if str(t, object(t, env["POSTKEEP_DB"])["value"]) != "/data/postkeep.db" {
		t.Errorf("POSTKEEP_DB = %#v", env["POSTKEEP_DB"])
	}
	for _, key := range []string{"POSTKEEP_AUTH_USERNAME", "POSTKEEP_AUTH_PASSWORD"} {
		ref := object(t, object(t, env[key])["valueFrom"])
		secret := object(t, ref["secretKeyRef"])
		if str(t, secret["name"]) != "postkeep-auth" {
			t.Errorf("%s secret = %#v", key, secret)
		}
	}

	requests := object(t, object(t, ctr["resources"])["requests"])
	limits := object(t, object(t, ctr["resources"])["limits"])
	if str(t, requests["cpu"]) != "50m" || str(t, requests["memory"]) != "64Mi" {
		t.Errorf("requests = %#v", requests)
	}
	if str(t, limits["cpu"]) != "500m" || str(t, limits["memory"]) != "256Mi" {
		t.Errorf("limits = %#v", limits)
	}
	if mem := quantityMi(t, str(t, limits["memory"])); mem > 512 {
		t.Errorf("memory limit %dMi is above the Pi budget", mem)
	}

	assertProbe(t, ctr, "livenessProbe", "/healthz")
	assertProbe(t, ctr, "readinessProbe", "/readyz")
	assertProbe(t, ctr, "startupProbe", "/readyz")

	sec := object(t, ctr["securityContext"])
	if sec["readOnlyRootFilesystem"] != true || sec["allowPrivilegeEscalation"] != false {
		t.Errorf("container securityContext = %#v", sec)
	}

	mounts := map[string]string{}
	for _, item := range slice(t, ctr["volumeMounts"]) {
		m := object(t, item)
		mounts[str(t, m["name"])] = str(t, m["mountPath"])
		if str(t, m["name"]) == "config" && str(t, m["subPath"]) != "postkeepd.yaml" {
			t.Errorf("config subPath = %q", m["subPath"])
		}
	}
	if mounts["data"] != "/data" || mounts["config"] != "/etc/postkeepd/postkeepd.yaml" {
		t.Errorf("mounts = %#v", mounts)
	}
	if mounts["webhook-secrets"] != webhookSecretDir {
		t.Errorf("webhook-secrets mount = %q, want %s", mounts["webhook-secrets"], webhookSecretDir)
	}
	for _, item := range slice(t, ctr["volumeMounts"]) {
		m := object(t, item)
		if str(t, m["name"]) == "webhook-secrets" && m["readOnly"] != true {
			t.Errorf("webhook-secrets mount is not readOnly: %#v", m)
		}
	}

	volumes := map[string]map[string]any{}
	for _, item := range slice(t, tmpl["volumes"]) {
		v := object(t, item)
		volumes[str(t, v["name"])] = v
	}
	claim := object(t, volumes["data"]["persistentVolumeClaim"])
	if str(t, claim["claimName"]) != "postkeep-data" {
		t.Errorf("claim = %#v", claim)
	}
	cfg := object(t, volumes["config"]["configMap"])
	if str(t, cfg["name"]) != "postkeep-config" {
		t.Errorf("config volume = %#v", cfg)
	}
	whSecret := object(t, volumes["webhook-secrets"]["secret"])
	if str(t, whSecret["secretName"]) != "postkeepd-webhook-secrets" {
		t.Errorf("webhook-secrets volume = %#v", whSecret)
	}
	if mode := integer(t, whSecret["defaultMode"]); mode&0o007 != 0 {
		t.Errorf("webhook-secrets defaultMode %#o is world-accessible", mode)
	}

	anns := object(t, object(t, object(t, spec["template"])["metadata"])["annotations"])
	if anns["prometheus.io/scrape"] != "true" || anns["prometheus.io/path"] != "/metrics" || anns["prometheus.io/port"] != "8080" {
		t.Errorf("pod annotations = %#v", anns)
	}

	ns := loadYAML(t, "namespace.yaml")
	if str(t, ns["kind"]) != "Namespace" {
		t.Errorf("namespace kind = %v", ns["kind"])
	}
	if got := annotation(t, ns, "kustomize.toolkit.fluxcd.io/prune"); got != "disabled" {
		t.Errorf("namespace prune annotation = %q", got)
	}

	pvc := loadYAML(t, "pvc.yaml")
	if got := annotation(t, pvc, "kustomize.toolkit.fluxcd.io/prune"); got != "disabled" {
		t.Errorf("pvc prune annotation = %q", got)
	}
	pvcSpec := object(t, pvc["spec"])
	if str(t, pvcSpec["storageClassName"]) != "local-path" {
		t.Errorf("storageClassName = %v", pvcSpec["storageClassName"])
	}
	modes := stringList(t, pvcSpec["accessModes"])
	if !contains(modes, "ReadWriteOnce") {
		t.Errorf("accessModes = %v", modes)
	}
	storage := str(t, object(t, object(t, pvcSpec["resources"])["requests"])["storage"])
	if storage != "1Gi" {
		t.Errorf("pvc storage = %q", storage)
	}

	svc := loadYAML(t, "service.yaml")
	if str(t, object(t, svc["spec"])["type"]) != "ClusterIP" {
		t.Errorf("service type = %#v", object(t, svc["spec"])["type"])
	}
	svcAnn := object(t, object(t, svc["metadata"])["annotations"])
	if svcAnn["prometheus.io/path"] != "/metrics" {
		t.Errorf("service annotations = %#v", svcAnn)
	}

	cfgFile := loadYAML(t, "postkeepd.yaml")
	if str(t, cfgFile["db"]) != "/data/postkeep.db" {
		t.Errorf("config db = %v", cfgFile["db"])
	}
	endpoints := slice(t, object(t, cfgFile["webhook"])["endpoints"])
	if len(endpoints) == 0 {
		t.Error("config has no webhook endpoint; postkeepd would refuse to start")
	}
	// PK-95: no secret in the ConfigMap. Every endpoint reads its HMAC
	// secret from the mounted postkeepd-webhook-secrets Secret.
	for _, item := range endpoints {
		ep := object(t, item)
		name := str(t, ep["name"])
		if _, ok := ep["secret"]; ok {
			t.Errorf("endpoint %s has an inline secret; use secret_file", name)
		}
		if got, want := str(t, ep["secret_file"]), webhookSecretDir+"/"+name; got != want {
			t.Errorf("endpoint %s secret_file = %q, want %q", name, got, want)
		}
	}
	if auth, ok := cfgFile["auth"].(map[string]any); ok {
		if _, ok := auth["password"]; ok {
			t.Error("postkeepd.yaml sets auth.password; it comes from the postkeep-auth Secret")
		}
	}
	rawCfg, err := os.ReadFile("postkeepd.yaml")
	if err != nil {
		t.Fatalf("read postkeepd.yaml: %v", err)
	}
	for _, line := range strings.Split(string(rawCfg), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		low := strings.ToLower(line)
		for _, p := range []string{"change-me", "changeme", "replace-me", "replaceme"} {
			if strings.Contains(low, p) {
				t.Errorf("postkeepd.yaml ships placeholder %q: %s", p, line)
			}
		}
	}

	ingress := loadYAML(t, "optional/ingress.yaml")
	if str(t, ingress["kind"]) != "Ingress" {
		t.Errorf("optional ingress kind = %v", ingress["kind"])
	}
	monitor := loadYAML(t, "optional/servicemonitor.yaml")
	if str(t, monitor["kind"]) != "ServiceMonitor" {
		t.Errorf("optional servicemonitor kind = %v", monitor["kind"])
	}
	ep := object(t, slice(t, object(t, monitor["spec"])["endpoints"])[0])
	if str(t, ep["path"]) != "/metrics" {
		t.Errorf("servicemonitor path = %v", ep["path"])
	}
}

func assertProbe(t *testing.T, ctr map[string]any, name, path string) {
	t.Helper()
	probe := object(t, ctr[name])
	httpGet := object(t, probe["httpGet"])
	if str(t, httpGet["path"]) != path {
		t.Errorf("%s path = %v", name, httpGet["path"])
	}
	if got := str(t, httpGet["port"]); got != "http" {
		t.Errorf("%s port = %q", name, got)
	}
}

func annotation(t *testing.T, doc map[string]any, key string) string {
	t.Helper()
	meta := object(t, doc["metadata"])
	anns := object(t, meta["annotations"])
	return str(t, anns[key])
}

func loadYAML(t *testing.T, name string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(b, &doc); err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return doc
}

func object(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("want mapping, got %T (%#v)", v, v)
	}
	return m
}

func slice(t *testing.T, v any) []any {
	t.Helper()
	s, ok := v.([]any)
	if !ok {
		t.Fatalf("want sequence, got %T (%#v)", v, v)
	}
	return s
}

func str(t *testing.T, v any) string {
	t.Helper()
	s, ok := v.(string)
	if !ok {
		t.Fatalf("want string, got %T (%#v)", v, v)
	}
	return s
}

func integer(t *testing.T, v any) int {
	t.Helper()
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case uint64:
		return int(n)
	default:
		t.Fatalf("want integer, got %T (%#v)", v, v)
		return 0
	}
}

func stringList(t *testing.T, v any) []string {
	t.Helper()
	raw := slice(t, v)
	out := make([]string, len(raw))
	for i, item := range raw {
		out[i] = str(t, item)
	}
	return out
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// quantityMi parses a Kubernetes memory quantity used in these manifests
// (Mi or Gi) into mebibytes.
func quantityMi(t *testing.T, q string) int {
	t.Helper()
	switch {
	case strings.HasSuffix(q, "Mi"):
		n, err := strconv.Atoi(strings.TrimSuffix(q, "Mi"))
		if err != nil {
			t.Fatalf("memory %q: %v", q, err)
		}
		return n
	case strings.HasSuffix(q, "Gi"):
		n, err := strconv.Atoi(strings.TrimSuffix(q, "Gi"))
		if err != nil {
			t.Fatalf("memory %q: %v", q, err)
		}
		return n * 1024
	default:
		t.Fatalf("memory %q is not Mi or Gi", q)
		return 0
	}
}
