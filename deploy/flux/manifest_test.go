package flux

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	imageName  = "gitea.wellhoner.com/stefan.wellhoner/postkeep"
	repoURL    = "https://gitea.wellhoner.com/stefan.wellhoner/postkeep.git"
	policyMark = `{"$imagepolicy": "flux-system:postkeep:tag"}`
)

func TestFluxManifests(t *testing.T) {
	kust := loadYAML(t, "kustomization.yaml")
	if got := str(t, kust["namespace"]); got != "flux-system" {
		t.Errorf("namespace = %q", got)
	}
	resources := stringList(t, kust["resources"])
	for _, want := range []string{
		"gitrepository.yaml",
		"kustomization-postkeep.yaml",
		"kustomization-flux.yaml",
		"imagerepository.yaml",
		"imagepolicy.yaml",
		"imageupdateautomation.yaml",
	} {
		if !contains(resources, want) {
			t.Errorf("kustomization resources missing %s: %v", want, resources)
		}
	}
	// The workload base stays separate so `kubectl apply -k deploy/k3s`
	// does not require the Flux CRDs.
	for _, skip := range []string{"../k3s", "deployment.yaml", "pvc.yaml"} {
		if contains(resources, skip) {
			t.Errorf("flux kustomization must not apply workload %s", skip)
		}
	}

	git := loadYAML(t, "gitrepository.yaml")
	if str(t, git["apiVersion"]) != "source.toolkit.fluxcd.io/v1" {
		t.Errorf("GitRepository apiVersion = %q", git["apiVersion"])
	}
	if str(t, git["kind"]) != "GitRepository" {
		t.Errorf("GitRepository kind = %q", git["kind"])
	}
	if name, ns := metaNameNS(t, git); name != "postkeep" || ns != "flux-system" {
		t.Errorf("GitRepository metadata = %s/%s", ns, name)
	}
	gitSpec := object(t, git["spec"])
	if str(t, gitSpec["url"]) != repoURL {
		t.Errorf("GitRepository url = %q", gitSpec["url"])
	}
	if str(t, object(t, gitSpec["ref"])["branch"]) != "main" {
		t.Errorf("GitRepository branch = %#v", gitSpec["ref"])
	}
	if str(t, object(t, gitSpec["secretRef"])["name"]) != "postkeep-git" {
		t.Errorf("GitRepository secretRef = %#v", gitSpec["secretRef"])
	}
	assertMinInterval(t, "GitRepository", gitSpec["interval"], 5*time.Minute)

	imgRepo := loadYAML(t, "imagerepository.yaml")
	if str(t, imgRepo["apiVersion"]) != "image.toolkit.fluxcd.io/v1" {
		t.Errorf("ImageRepository apiVersion = %q", imgRepo["apiVersion"])
	}
	if str(t, imgRepo["kind"]) != "ImageRepository" {
		t.Errorf("ImageRepository kind = %q", imgRepo["kind"])
	}
	imgSpec := object(t, imgRepo["spec"])
	if str(t, imgSpec["image"]) != imageName {
		t.Errorf("ImageRepository image = %q", imgSpec["image"])
	}
	if str(t, object(t, imgSpec["secretRef"])["name"]) != "postkeep-registry" {
		t.Errorf("ImageRepository secretRef = %#v", imgSpec["secretRef"])
	}
	assertMinInterval(t, "ImageRepository", imgSpec["interval"], 10*time.Minute)

	policy := loadYAML(t, "imagepolicy.yaml")
	if str(t, policy["apiVersion"]) != "image.toolkit.fluxcd.io/v1" {
		t.Errorf("ImagePolicy apiVersion = %q", policy["apiVersion"])
	}
	if str(t, policy["kind"]) != "ImagePolicy" {
		t.Errorf("ImagePolicy kind = %q", policy["kind"])
	}
	if name, ns := metaNameNS(t, policy); name != "postkeep" || ns != "flux-system" {
		t.Errorf("ImagePolicy metadata = %s/%s", ns, name)
	}
	polSpec := object(t, policy["spec"])
	if str(t, object(t, polSpec["imageRepositoryRef"])["name"]) != "postkeep" {
		t.Errorf("imageRepositoryRef = %#v", polSpec["imageRepositoryRef"])
	}
	filter := object(t, polSpec["filterTags"])
	if got := str(t, filter["pattern"]); got != `^[0-9]+\.[0-9]+\.[0-9]+$` {
		t.Errorf("filterTags.pattern = %q", got)
	}
	semver := object(t, object(t, polSpec["policy"])["semver"])
	if str(t, semver["range"]) != ">=0.0.0" {
		t.Errorf("semver range = %#v", semver)
	}

	auto := loadYAML(t, "imageupdateautomation.yaml")
	if str(t, auto["apiVersion"]) != "image.toolkit.fluxcd.io/v1" {
		t.Errorf("ImageUpdateAutomation apiVersion = %q", auto["apiVersion"])
	}
	if str(t, auto["kind"]) != "ImageUpdateAutomation" {
		t.Errorf("ImageUpdateAutomation kind = %q", auto["kind"])
	}
	autoSpec := object(t, auto["spec"])
	assertMinInterval(t, "ImageUpdateAutomation", autoSpec["interval"], 15*time.Minute)
	src := object(t, autoSpec["sourceRef"])
	if str(t, src["kind"]) != "GitRepository" || str(t, src["name"]) != "postkeep" {
		t.Errorf("sourceRef = %#v", src)
	}
	gitCfg := object(t, autoSpec["git"])
	if str(t, object(t, object(t, gitCfg["checkout"])["ref"])["branch"]) != "main" {
		t.Errorf("checkout = %#v", gitCfg["checkout"])
	}
	if str(t, object(t, gitCfg["push"])["branch"]) != "main" {
		t.Errorf("push = %#v", gitCfg["push"])
	}
	author := object(t, object(t, gitCfg["commit"])["author"])
	if str(t, author["name"]) == "" || str(t, author["email"]) == "" {
		t.Errorf("commit author = %#v", author)
	}
	msg := str(t, object(t, gitCfg["commit"])["messageTemplate"])
	if !strings.Contains(msg, "Signed-off-by:") {
		t.Errorf("commit template missing Signed-off-by: %q", msg)
	}
	if !strings.Contains(msg, "[skip ci]") {
		t.Errorf("commit template missing [skip ci]: %q", msg)
	}
	if strings.Contains(msg, "Assisted-by:") {
		t.Errorf("commit template should not have Assisted-by: %q", msg)
	}
	update := object(t, autoSpec["update"])
	if str(t, update["path"]) != "./deploy/k3s" {
		t.Errorf("update.path = %q", update["path"])
	}
	if str(t, update["strategy"]) != "Setters" {
		t.Errorf("update.strategy = %q", update["strategy"])
	}

	app := loadYAML(t, "kustomization-postkeep.yaml")
	if str(t, app["apiVersion"]) != "kustomize.toolkit.fluxcd.io/v1" || str(t, app["kind"]) != "Kustomization" {
		t.Errorf("postkeep Kustomization = %s %s", app["apiVersion"], app["kind"])
	}
	if name, ns := metaNameNS(t, app); name != "postkeep" || ns != "flux-system" {
		t.Errorf("postkeep Kustomization metadata = %s/%s", ns, name)
	}
	appSpec := object(t, app["spec"])
	if str(t, appSpec["path"]) != "./deploy/k3s" {
		t.Errorf("postkeep path = %q", appSpec["path"])
	}
	if appSpec["prune"] != true {
		t.Errorf("postkeep prune = %#v", appSpec["prune"])
	}
	appSrc := object(t, appSpec["sourceRef"])
	if str(t, appSrc["kind"]) != "GitRepository" || str(t, appSrc["name"]) != "postkeep" {
		t.Errorf("postkeep sourceRef = %#v", appSrc)
	}
	assertMinInterval(t, "Kustomization postkeep", appSpec["interval"], 5*time.Minute)

	self := loadYAML(t, "kustomization-flux.yaml")
	selfSpec := object(t, self["spec"])
	if str(t, selfSpec["path"]) != "./deploy/flux" {
		t.Errorf("postkeep-flux path = %q", selfSpec["path"])
	}
	if name, ns := metaNameNS(t, self); name != "postkeep-flux" || ns != "flux-system" {
		t.Errorf("postkeep-flux metadata = %s/%s", ns, name)
	}
	assertMinInterval(t, "Kustomization postkeep-flux", selfSpec["interval"], 15*time.Minute)
}

func TestK3sImagePolicyMarker(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "k3s", "kustomization.yaml"))
	if err != nil {
		t.Fatalf("read k3s kustomization: %v", err)
	}
	body := string(raw)
	if !strings.Contains(body, policyMark) {
		t.Errorf("deploy/k3s/kustomization.yaml missing image policy marker %s", policyMark)
	}
	kust := loadYAML(t, filepath.Join("..", "k3s", "kustomization.yaml"))
	for _, res := range stringList(t, kust["resources"]) {
		if strings.Contains(res, "flux") {
			t.Errorf("deploy/k3s must not include Flux CR %s", res)
		}
	}
}

func metaNameNS(t *testing.T, doc map[string]any) (string, string) {
	t.Helper()
	meta := object(t, doc["metadata"])
	return str(t, meta["name"]), str(t, meta["namespace"])
}

func assertMinInterval(t *testing.T, name string, v any, least time.Duration) {
	t.Helper()
	s := str(t, v)
	d, err := time.ParseDuration(s)
	if err != nil {
		t.Fatalf("%s interval %q: %v", name, s, err)
	}
	if d < least {
		t.Errorf("%s interval %s is below the Pi-friendly minimum %s", name, d, least)
	}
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
