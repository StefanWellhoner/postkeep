package main

import (
	"context"
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLinuxStaticBinaries(t *testing.T) {
	// Cross-compiling both linux architectures is slow on the Pi runner, so
	// this test is opt-in. CI sets POSTKEEP_STATIC_BINARY_TEST=1 on pushes
	// to main and on v* release jobs (PK-92).
	if os.Getenv("POSTKEEP_STATIC_BINARY_TEST") != "1" {
		t.Skip("set POSTKEEP_STATIC_BINARY_TEST=1 to build and check the linux static binaries")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not on PATH")
	}

	tests := []struct {
		goarch  string
		machine elf.Machine
	}{
		{goarch: "amd64", machine: elf.EM_X86_64},
		{goarch: "arm64", machine: elf.EM_AARCH64},
	}
	for _, tt := range tests {
		t.Run(tt.goarch, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "postkeepd")
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-o", out, ".")
			cmd.Env = linuxBuildEnv(tt.goarch)
			if outBytes, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("go build linux/%s: %v\n%s", tt.goarch, err, outBytes)
			}

			f, err := elf.Open(out)
			if err != nil {
				t.Fatalf("elf.Open: %v", err)
			}
			defer f.Close()
			if f.Class != elf.ELFCLASS64 {
				t.Errorf("ELF class: got %s, want ELFCLASS64", f.Class)
			}
			if f.Machine != tt.machine {
				t.Errorf("ELF machine: got %s, want %s", f.Machine, tt.machine)
			}
			libs, err := f.ImportedLibraries()
			if err != nil {
				t.Fatalf("ImportedLibraries: %v", err)
			}
			if len(libs) != 0 {
				t.Errorf("binary is not statically linked; imported libraries: %v", libs)
			}
		})
	}
}

// linuxBuildEnv is a clean CGO-disabled linux cross-compile environment.
// -race is stripped from GOFLAGS so a parent `go test -race` cannot leak
// into a cross-build (the race detector is host-arch only).
func linuxBuildEnv(goarch string) []string {
	env := os.Environ()
	out := make([]string, 0, len(env)+4)
	for _, e := range env {
		switch {
		case strings.HasPrefix(e, "CGO_ENABLED="),
			strings.HasPrefix(e, "GOOS="),
			strings.HasPrefix(e, "GOARCH="):
			continue
		case strings.HasPrefix(e, "GOFLAGS="):
			var kept []string
			for _, f := range strings.Fields(strings.TrimPrefix(e, "GOFLAGS=")) {
				if f != "-race" && f != "--race" {
					kept = append(kept, f)
				}
			}
			out = append(out, "GOFLAGS="+strings.Join(kept, " "))
		default:
			out = append(out, e)
		}
	}
	return append(out, "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+goarch)
}
