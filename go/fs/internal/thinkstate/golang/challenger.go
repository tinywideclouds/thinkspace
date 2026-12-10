package golang

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/generic"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

const adversarialTestSuffix = "_adversarial_test.go"

var _ thinkstate.Challenger = (*ThinkState)(nil)

// IsChallengeFile reports whether slashPath is a Go adversarial test suite (*_adversarial_test.go).
func (s *ThinkState) IsChallengeFile(slashPath string) bool {
	clean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(slashPath)))
	return strings.HasSuffix(clean, adversarialTestSuffix)
}

// ChallengeVerifier returns a module-aware CIVerifier configured with `-race` and a strict timeout.
func (s *ThinkState) ChallengeVerifier() thinkstate.Verifier {
	verifyCmds := s.config.Challenge.Verify
	if len(verifyCmds) == 0 {
		verifyCmds = []string{"go test -race -count=1 ./..."}
	}
	markers := s.config.Toolchain.MarkerFiles
	if len(markers) == 0 {
		markers = []string{"go.mod"}
	}
	return generic.NewCIVerifier(thinkstate.ToolchainConfig{
		MarkerFiles: markers,
		Verify:      verifyCmds,
	}, s.config.Challenge.Timeout())
}

// ChallengePatcher wraps the model's patcher so the adversarial agent can ONLY write
// valid Go `*_adversarial_test.go` files belonging to an external `<pkg>_test` package.
func (s *ThinkState) ChallengePatcher(challengerModel string) workbench.Patcher {
	base := s.PatcherForModel(challengerModel)
	return &guardedPatcher{
		inner: base,
		validateWrite: func(cleanPath string, data []byte) error {
			if !strings.HasSuffix(cleanPath, adversarialTestSuffix) {
				return fmt.Errorf("adversarial challenger may only write *%s files (rejected write to %q)", adversarialTestSuffix, cleanPath)
			}
			fset := token.NewFileSet()
			parsed, err := parser.ParseFile(fset, cleanPath, data, parser.PackageClauseOnly)
			if err != nil || parsed == nil || parsed.Name == nil {
				return fmt.Errorf("adversarial test file %q is missing a valid Go package clause: %w", cleanPath, err)
			}
			if !strings.HasSuffix(parsed.Name.Name, "_test") {
				return fmt.Errorf("adversarial test file %q must declare an external black-box package ending in '_test' (got 'package %s')", cleanPath, parsed.Name.Name)
			}
			return nil
		},
		validateRemove: func(cleanPath string) error {
			if !strings.HasSuffix(cleanPath, adversarialTestSuffix) {
				return fmt.Errorf("adversarial challenger may not remove non-adversarial file %q", cleanPath)
			}
			return nil
		},
	}
}

// LockedRepairPatcher wraps the worker/synthesis patcher to block modifications or deletions
// of locked adversarial test files so a repair worker must fix the implementation rather than weakening the test.
func (s *ThinkState) LockedRepairPatcher(workerModel string, lockedChallengePaths []string) workbench.Patcher {
	base := s.PatcherForModel(workerModel)
	locked := make(map[string]bool, len(lockedChallengePaths))
	for _, p := range lockedChallengePaths {
		clean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(p)))
		if clean != "" && clean != "." {
			locked[clean] = true
		}
	}
	guardPath := func(cleanPath string) error {
		if locked[cleanPath] || strings.HasSuffix(cleanPath, adversarialTestSuffix) {
			return fmt.Errorf("repair worker is not permitted to modify locked adversarial test file %q; fix the implementation or standard *_test.go files instead", cleanPath)
		}
		return nil
	}
	return &guardedPatcher{
		inner:          base,
		validateWrite:  func(cleanPath string, _ []byte) error { return guardPath(cleanPath) },
		validateRemove: guardPath,
	}
}

// ExtractPublicSurface reads non-test Go source files (plus go.mod) from reader and renders
// ONLY exported package declarations, exported types/struct fields/interfaces, exported constants/vars,
// and exported function/method signatures with all implementation bodies and unexported references stripped.
func (s *ThinkState) ExtractPublicSurface(
	ctx context.Context,
	reader workbench.FileReader,
	targetPaths []string,
) (string, error) {
	if reader == nil {
		return "", fmt.Errorf("workbench reader is nil")
	}

	sortedPaths := make([]string, 0, len(targetPaths))
	seen := make(map[string]bool, len(targetPaths))
	for _, raw := range targetPaths {
		clean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(raw)))
		if clean == "" || clean == "." || seen[clean] {
			continue
		}
		if strings.HasSuffix(clean, "_test.go") {
			continue
		}
		seen[clean] = true
		sortedPaths = append(sortedPaths, clean)
	}
	slices.Sort(sortedPaths)

	var sb strings.Builder
	for _, relPath := range sortedPaths {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		rawBytes, readErr := reader.ReadFile(ctx, relPath)
		if readErr != nil {
			if errors.Is(readErr, os.ErrNotExist) || strings.Contains(strings.ToLower(readErr.Error()), "not found") || strings.Contains(strings.ToLower(readErr.Error()), "not exist") {
				continue
			}
			return "", fmt.Errorf("reading %s for public surface extraction: %w", relPath, readErr)
		}

		if filepath.Base(relPath) == "go.mod" {
			fmt.Fprintf(&sb, "#### Module `%s`\n```mod\n%s\n```\n\n", relPath, strings.TrimSpace(string(rawBytes)))
			continue
		}
		if !strings.HasSuffix(relPath, ".go") {
			continue
		}

		skeleton, pkgName := extractExportedGoSkeleton(relPath, string(rawBytes))
		if skeleton == "" {
			continue
		}
		fmt.Fprintf(&sb, "#### Public API Surface `%s` (`package %s` — test from `package %s_test`)\n```go\n%s\n```\n\n",
			relPath, pkgName, pkgName, skeleton)
	}

	return strings.TrimSpace(sb.String()), nil
}

var predeclaredGoIdents = map[string]bool{
	"bool": true, "byte": true, "complex64": true, "complex128": true,
	"error": true, "float32": true, "float64": true,
	"int": true, "int8": true, "int16": true, "int32": true, "int64": true,
	"rune": true, "string": true,
	"uint": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true, "uintptr": true,
	"any": true, "comparable": true,
	"true": true, "false": true, "iota": true, "nil": true,
}

func exprReferencesUnexportedIdent(expr ast.Expr) bool {
	leaks := false
	ast.Inspect(expr, func(n ast.Node) bool {
		if leaks || n == nil {
			return false
		}
		if sel, isSel := n.(*ast.SelectorExpr); isSel {
			if sel.Sel != nil && !ast.IsExported(sel.Sel.Name) {
				leaks = true
				return false
			}
			return true
		}
		if id, isIdent := n.(*ast.Ident); isIdent {
			if !predeclaredGoIdents[id.Name] && !ast.IsExported(id.Name) {
				leaks = true
				return false
			}
		}
		return true
	})
	return leaks
}

func extractExportedGoSkeleton(filename string, src string) (skeleton string, pkgName string) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, parser.ParseComments)
	if err != nil || file.Name == nil {
		return "", ""
	}
	pkgName = file.Name.Name

	var keptDecls []ast.Decl
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			if d.Tok == token.IMPORT {
				continue
			}
			var keptSpecs []ast.Spec
			for _, spec := range d.Specs {
				switch sp := spec.(type) {
				case *ast.TypeSpec:
					if !ast.IsExported(sp.Name.Name) {
						continue
					}
					if st, isStruct := sp.Type.(*ast.StructType); isStruct && st.Fields != nil {
						var exportedFields []*ast.Field
						for _, field := range st.Fields.List {
							if len(field.Names) == 0 {
								if isExportedTypeExpr(field.Type) {
									exportedFields = append(exportedFields, field)
								}
								continue
							}
							var expNames []*ast.Ident
							for _, ident := range field.Names {
								if ast.IsExported(ident.Name) {
									expNames = append(expNames, ident)
								}
							}
							if len(expNames) > 0 {
								fieldCopy := *field
								fieldCopy.Names = expNames
								exportedFields = append(exportedFields, &fieldCopy)
							}
						}
						stCopy := *st
						fieldsCopy := *st.Fields
						fieldsCopy.List = exportedFields
						stCopy.Fields = &fieldsCopy
						spCopy := *sp
						spCopy.Type = &stCopy
						keptSpecs = append(keptSpecs, &spCopy)
						continue
					}
					if iface, isIface := sp.Type.(*ast.InterfaceType); isIface && iface.Methods != nil {
						var exportedMethods []*ast.Field
						for _, method := range iface.Methods.List {
							if len(method.Names) == 0 {
								if isExportedTypeExpr(method.Type) {
									exportedMethods = append(exportedMethods, method)
								}
								continue
							}
							var expNames []*ast.Ident
							for _, ident := range method.Names {
								if ast.IsExported(ident.Name) {
									expNames = append(expNames, ident)
								}
							}
							if len(expNames) > 0 {
								methodCopy := *method
								methodCopy.Names = expNames
								exportedMethods = append(exportedMethods, &methodCopy)
							}
						}
						ifaceCopy := *iface
						methodsCopy := *iface.Methods
						methodsCopy.List = exportedMethods
						ifaceCopy.Methods = &methodsCopy
						spCopy := *sp
						spCopy.Type = &ifaceCopy
						keptSpecs = append(keptSpecs, &spCopy)
						continue
					}
					keptSpecs = append(keptSpecs, sp)

				case *ast.ValueSpec:
					var expNames []*ast.Ident
					var safeValues []ast.Expr
					allValuesSafe := len(sp.Values) == len(sp.Names) && d.Tok == token.CONST
					for idx, ident := range sp.Names {
						if ast.IsExported(ident.Name) {
							expNames = append(expNames, ident)
							if allValuesSafe {
								if exprReferencesUnexportedIdent(sp.Values[idx]) {
									allValuesSafe = false
								} else {
									safeValues = append(safeValues, sp.Values[idx])
								}
							}
						}
					}
					if len(expNames) > 0 {
						valCopy := *sp
						valCopy.Names = expNames
						if d.Tok == token.VAR || !allValuesSafe {
							valCopy.Values = nil
							if d.Tok == token.CONST && valCopy.Type == nil {
								// Omit untyped exported const whose value depended on unexported symbols so format.Node stays valid Go
								continue
							}
						} else {
							valCopy.Values = safeValues
						}
						keptSpecs = append(keptSpecs, &valCopy)
					}
				}
			}
			if len(keptSpecs) > 0 {
				declCopy := *d
				declCopy.Specs = keptSpecs
				keptDecls = append(keptDecls, &declCopy)
			}

		case *ast.FuncDecl:
			if !ast.IsExported(d.Name.Name) {
				continue
			}
			if d.Recv != nil && len(d.Recv.List) > 0 && !isExportedTypeExpr(d.Recv.List[0].Type) {
				continue
			}
			fnCopy := *d
			fnCopy.Body = nil
			keptDecls = append(keptDecls, &fnCopy)
		}
	}

	if len(keptDecls) == 0 {
		return "", pkgName
	}

	skeletonFile := &ast.File{
		Name:  file.Name,
		Decls: keptDecls,
	}
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, skeletonFile); err != nil {
		return "", pkgName
	}
	return strings.TrimSpace(buf.String()), pkgName
}

func isExportedTypeExpr(expr ast.Expr) bool {
	switch t := expr.(type) {
	case *ast.Ident:
		return ast.IsExported(t.Name) || predeclaredGoIdents[t.Name]
	case *ast.StarExpr:
		return isExportedTypeExpr(t.X)
	case *ast.IndexExpr:
		return isExportedTypeExpr(t.X)
	case *ast.IndexListExpr:
		return isExportedTypeExpr(t.X)
	case *ast.SelectorExpr:
		return ast.IsExported(t.Sel.Name)
	default:
		return false
	}
}

type guardedPatcher struct {
	inner          workbench.Patcher
	validateWrite  func(cleanPath string, data []byte) error
	validateRemove func(cleanPath string) error
}

func (p *guardedPatcher) SystemInstructions() string {
	if p.inner == nil {
		return ""
	}
	return p.inner.SystemInstructions()
}

func (p *guardedPatcher) Apply(ctx context.Context, fs workbench.FileWorkspace, llmOutput string) error {
	if p.inner == nil {
		return fmt.Errorf("underlying patcher is nil")
	}
	return p.inner.Apply(ctx, &guardedWorkspace{
		FileWorkspace:  fs,
		validateWrite:  p.validateWrite,
		validateRemove: p.validateRemove,
	}, llmOutput)
}

type guardedWorkspace struct {
	workbench.FileWorkspace
	validateWrite  func(cleanPath string, data []byte) error
	validateRemove func(cleanPath string) error
}

func (w *guardedWorkspace) WriteFile(ctx context.Context, path string, data []byte) error {
	cleanPath := filepath.ToSlash(filepath.Clean(strings.TrimSpace(path)))
	if w.validateWrite != nil {
		if err := w.validateWrite(cleanPath, data); err != nil {
			return err
		}
	}
	return w.FileWorkspace.WriteFile(ctx, path, data)
}

func (w *guardedWorkspace) RemoveFile(ctx context.Context, path string) error {
	cleanPath := filepath.ToSlash(filepath.Clean(strings.TrimSpace(path)))
	if w.validateRemove != nil {
		if err := w.validateRemove(cleanPath); err != nil {
			return err
		}
	}
	return w.FileWorkspace.RemoveFile(ctx, path)
}
