package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestVersionFlag(t *testing.T) {
	var buf bytes.Buffer
	if err := run(context.Background(), []string{"-version"}, &buf, func(string) { t.Error("started") }); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	if !strings.Contains(got, "postkeepd") {
		t.Fatalf("version output %q does not contain postkeepd", got)
	}
	if !strings.Contains(got, version) {
		t.Fatalf("version output %q does not contain version %q", got, version)
	}
	if !strings.Contains(got, commit) {
		t.Fatalf("version output %q does not contain commit %q", got, commit)
	}
}

func TestVersionFlagSkipsConfig(t *testing.T) {
	var buf bytes.Buffer
	if err := run(context.Background(), []string{"-version", "-config", "missing.yaml"}, &buf, func(string) { t.Error("started") }); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "postkeepd") {
		t.Fatalf("version output %q", buf.String())
	}
}
