package docker_test

import (
	"archive/tar"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/docker"
)

func TestNewDirectoryBuildSource_StreamsCleanPOSIXTarAndSkipsIgnoredArtifacts(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	files := map[string]string{
		"go.work":                         "go 1.27\n",
		"docker/golang-plugin.Dockerfile": "FROM golang:1.27-bookworm\n",
		"fs/cmd/golang-plugin/main.go":    "package main\nfunc main() {}\n",
		".git/HEAD":                       "ref: refs/heads/main\n",
		"node_modules/pkg/index.js":       "ignored",
		"fs/server.exe":                   "binary-ignored",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatalf("MkdirAll failed: %v", err)
		}
		if err := os.WriteFile(full, []byte(content), 0644); err != nil {
			t.Fatalf("WriteFile failed: %v", err)
		}
	}

	src := docker.NewDirectoryBuildSource(root, "docker/golang-plugin.Dockerfile")
	reader, dockerfile, err := src(ctx, docker.DefaultGolangImage)
	if err != nil {
		t.Fatalf("BuildSource failed: %v", err)
	}
	if dockerfile != "docker/golang-plugin.Dockerfile" {
		t.Errorf("unexpected dockerfile path: %q", dockerfile)
	}

	seen := make(map[string]bool)
	tr := tar.NewReader(reader)
	for {
		hdr, nextErr := tr.Next()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			t.Fatalf("tar.Next failed: %v", nextErr)
		}
		seen[hdr.Name] = true
	}

	for _, want := range []string{
		"go.work",
		"docker/golang-plugin.Dockerfile",
		"fs/cmd/golang-plugin/main.go",
	} {
		if !seen[want] {
			t.Errorf("expected %q in tar archive, got entries %v", want, seen)
		}
	}

	for _, forbidden := range []string{
		".git/HEAD",
		"node_modules/pkg/index.js",
		"fs/server.exe",
	} {
		if seen[forbidden] {
			t.Errorf("expected %q to be excluded from tar build context", forbidden)
		}
	}
}
