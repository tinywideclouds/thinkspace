package docker

import (
	"archive/tar"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

var ignoredBuildContextDirs = map[string]bool{
	".angular":     true,
	".git":         true,
	".graphdb":     true,
	".idea":        true,
	".vscode":      true,
	"coverage":     true,
	"dist":         true,
	"node_modules": true,
	"tmp":          true,
	"vendor":       true,
}

func shouldSkipBuildPath(relSlash string, isDir bool) bool {
	if relSlash == "" || relSlash == "." {
		return false
	}
	for _, seg := range strings.Split(relSlash, "/") {
		if ignoredBuildContextDirs[seg] {
			return true
		}
	}
	if !isDir {
		ext := strings.ToLower(path.Ext(relSlash))
		if ext == ".exe" || ext == ".test" || ext == ".bak" {
			return true
		}
	}
	return false
}

// NewDirectoryBuildSource returns a BuildSource that streams contextRootDir (e.g. the `go/` workspace root)
// as a POSIX tar archive with dockerfileRelSlash (e.g. "docker/golang-plugin.Dockerfile") as the build target.
func NewDirectoryBuildSource(contextRootDir string, dockerfileRelSlash string) BuildSource {
	cleanRoot := filepath.Clean(contextRootDir)
	cleanDockerfile := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(dockerfileRelSlash)), "./")

	return func(ctx context.Context, _ string) (io.Reader, string, error) {
		info, err := os.Stat(cleanRoot)
		if err != nil || !info.IsDir() {
			return nil, "", fmt.Errorf("docker build context root %q not found: %w", cleanRoot, err)
		}
		dfDiskPath := filepath.Join(cleanRoot, filepath.FromSlash(cleanDockerfile))
		if _, dfErr := os.Stat(dfDiskPath); dfErr != nil {
			return nil, "", fmt.Errorf("dockerfile %q not found under %q: %w", cleanDockerfile, cleanRoot, dfErr)
		}

		pr, pw := io.Pipe()
		go func() {
			tw := tar.NewWriter(pw)
			walkErr := filepath.WalkDir(cleanRoot, func(fullPath string, d fs.DirEntry, walkInErr error) error {
				if walkInErr != nil {
					return walkInErr
				}
				if err := ctx.Err(); err != nil {
					return err
				}

				rel, relErr := filepath.Rel(cleanRoot, fullPath)
				if relErr != nil {
					return relErr
				}
				relSlash := filepath.ToSlash(rel)
				if relSlash == "." {
					return nil
				}

				if shouldSkipBuildPath(relSlash, d.IsDir()) {
					if d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}

				if d.Type()&os.ModeSymlink != 0 {
					return nil
				}

				fi, statErr := d.Info()
				if statErr != nil {
					return statErr
				}

				hdr, hdrErr := tar.FileInfoHeader(fi, "")
				if hdrErr != nil {
					return hdrErr
				}
				hdr.Name = relSlash
				if d.IsDir() {
					if !strings.HasSuffix(hdr.Name, "/") {
						hdr.Name += "/"
					}
					hdr.Mode = 0755
				} else if strings.HasSuffix(relSlash, ".sh") {
					hdr.Mode = 0755
				} else if hdr.Mode&0777 == 0 {
					hdr.Mode = 0644
				}

				if writeHdrErr := tw.WriteHeader(hdr); writeHdrErr != nil {
					return writeHdrErr
				}
				if d.IsDir() {
					return nil
				}

				f, openErr := os.Open(fullPath)
				if openErr != nil {
					return openErr
				}
				_, copyErr := io.Copy(tw, f)
				_ = f.Close()
				return copyErr
			})

			closeTarErr := tw.Close()
			if walkErr != nil {
				_ = pw.CloseWithError(walkErr)
				return
			}
			if closeTarErr != nil {
				_ = pw.CloseWithError(closeTarErr)
				return
			}
			_ = pw.Close()
		}()

		return pr, cleanDockerfile, nil
	}
}
