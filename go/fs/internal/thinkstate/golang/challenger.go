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
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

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

func isRaceUnsupportedToolchainOutput(msg string) bool {
	return strings.Contains(msg, "-race requires cgo") ||
		strings.Contains(msg, "cgo: C compiler") ||
		strings.Contains(msg, "-race is not supported")
}

func stripRaceFlagFromCommands(cmds []string) ([]string, bool) {
	out := make([]string, 0, len(cmds))
	changed := false
	for _, cmd := range cmds {
		fields := strings.Fields(cmd)
		filtered := make([]string, 0, len(fields))
		for _, f := range fields {
			if f == "-race" || strings.HasPrefix(f, "-race=") {
				changed = true
				continue
			}
			filtered = append(filtered, f)
		}
		if len(filtered) > 0 {
			out = append(out, strings.Join(filtered, " "))
		}
	}
	return out, changed
}

type goChallengeVerifier struct {
	markers []string
	cmds    []string
	timeout time.Duration
}

func (v *goChallengeVerifier) Verify(ctx context.Context, runner workbench.CommandRunner) error {
	primary := generic.NewCIVerifier(thinkstate.ToolchainConfig{
		MarkerFiles: v.markers,
		Verify:      v.cmds,
	}, v.timeout)

	err := primary.Verify(ctx, runner)
	if err == nil || !isRaceUnsupportedToolchainOutput(err.Error()) {
		return err
	}

	fallbackCmds, stripped := stripRaceFlagFromCommands(v.cmds)
	if !stripped {
		return err
	}
	slog.WarnContext(ctx, "host lacks CGO/C compiler required for 'go test -race'; retrying adversarial challenge without -race", "reason", err.Error())
	fallback := generic.NewCIVerifier(thinkstate.ToolchainConfig{
		MarkerFiles: v.markers,
		Verify:      fallbackCmds,
	}, v.timeout)
	return fallback.Verify(ctx, runner)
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
	return &goChallengeVerifier{
		markers: markers,
		cmds:    verifyCmds,
		timeout: s.config.Challenge.Timeout(),
	}
}

func (s *ThinkState) rawBasePatcherForModel(modelName string) workbench.Patcher {
	formatName, instructions := s.config.Roles.Worker.PatcherSpecForModel(modelName, thinkstate.PatchFormatASTJSON)
	base, ok := thinkstate.DefaultPatcherRegistry().Build(formatName, instructions)
	if !ok {
		base = NewGoASTPatcher(instructions, false)
	}
	return base
}

// ChallengePatcher wraps the model's patcher so the adversarial agent can ONLY write
// valid Go `*_adversarial_test.go` files belonging to an external `<pkg>_test` package.
// Path and package-clause guards execute BEFORE any goimports filesystem post-processing.
func (s *ThinkState) ChallengePatcher(challengerModel string) workbench.Patcher {
	base := s.rawBasePatcherForModel(challengerModel)
	return &guardedPatcher{
		inner:         base,
		formatImports: s.options.FormatImports,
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
	base := s.rawBasePatcherForModel(workerModel)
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
		formatImports:  s.options.FormatImports,
		validateWrite:  func(cleanPath string, _ []byte) error { return guardPath(cleanPath) },
		validateRemove: guardPath,
	}
}

// ExtractPublicSurface reads non-test Go source files (plus go.mod) from reader and renders
// ONLY exported package declarations, referenced imports, exported types/struct fields/interfaces,
// exported constants/vars, and exported function/method signatures with all implementation bodies
// and unexported references stripped.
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
	if expr == nil {
		return false
	}
	leaks := false
	ast.Inspect(expr, func(n ast.Node) bool {
		if leaks || n == nil {
			return false
		}
		switch node := n.(type) {
		case *ast.FuncType:
			// Inspect ONLY parameter/result/type-param type expressions, never lowercase parameter variable names!
			if node.TypeParams != nil {
				for _, f := range node.TypeParams.List {
					if exprReferencesUnexportedIdent(f.Type) {
						leaks = true
						return false
					}
				}
			}
			if node.Params != nil {
				for _, f := range node.Params.List {
					if exprReferencesUnexportedIdent(f.Type) {
						leaks = true
						return false
					}
				}
			}
			if node.Results != nil {
				for _, f := range node.Results.List {
					if exprReferencesUnexportedIdent(f.Type) {
						leaks = true
						return false
					}
				}
			}
			return false

		case *ast.SelectorExpr:
			if node.Sel != nil && !ast.IsExported(node.Sel.Name) {
				leaks = true
				return false
			}
			// Package qualifier `pkg.ExportedType` has lowercase `pkg`; do not flag `node.X` as unexported!
			if _, pkgIdent := node.X.(*ast.Ident); pkgIdent {
				return false
			}
			return true

		case *ast.Ident:
			if !predeclaredGoIdents[node.Name] && !ast.IsExported(node.Name) {
				leaks = true
				return false
			}
			return false
		}
		return true
	})
	return leaks
}

func collectReferencedSelectorPackages(decls []ast.Decl) map[string]bool {
	pkgs := make(map[string]bool)
	for _, d := range decls {
		ast.Inspect(d, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if pkgIdent, isIdent := sel.X.(*ast.Ident); isIdent && pkgIdent.Name != "" {
					pkgs[pkgIdent.Name] = true
				}
			}
			return true
		})
	}
	return pkgs
}

func importLocalName(spec *ast.ImportSpec) string {
	if spec == nil {
		return ""
	}
	if spec.Name != nil && spec.Name.Name != "" && spec.Name.Name != "_" && spec.Name.Name != "." {
		return spec.Name.Name
	}
	if spec.Path == nil {
		return ""
	}
	rawPath := strings.Trim(spec.Path.Value, `"`)
	base := path.Base(rawPath)
	// Strip major version suffix like /v2 -> parent segment
	if len(base) >= 2 && base[0] == 'v' && base[1] >= '0' && base[1] <= '9' {
		dir := path.Dir(rawPath)
		if dir != "." && dir != "/" {
			base = path.Base(dir)
		}
	}
	return strings.TrimPrefix(base, "go-")
}

func extractExportedGoSkeleton(filename string, src string) (skeleton string, pkgName string) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, parser.ParseComments)
	if err != nil || file.Name == nil {
		return "", ""
	}
	pkgName = file.Name.Name

	var importDecls []*ast.GenDecl
	var keptDecls []ast.Decl

	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			if d.Tok == token.IMPORT {
				importDecls = append(importDecls, d)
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
							if exprReferencesUnexportedIdent(field.Type) {
								continue
							}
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
							if exprReferencesUnexportedIdent(method.Type) {
								continue
							}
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
					if exprReferencesUnexportedIdent(sp.Type) {
						continue
					}
					keptSpecs = append(keptSpecs, sp)

				case *ast.ValueSpec:
					if sp.Type != nil && exprReferencesUnexportedIdent(sp.Type) {
						continue
					}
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
			if exprReferencesUnexportedIdent(d.Type) {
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

	// Retain only import specs referenced by exported API signatures so external packages
	// (like context.Context, http.Handler, uuid.UUID) are clear without leaking body-only imports.
	refPkgs := collectReferencedSelectorPackages(keptDecls)
	var finalDecls []ast.Decl
	if len(refPkgs) > 0 {
		for _, impDecl := range importDecls {
			var usedSpecs []ast.Spec
			for _, rawSpec := range impDecl.Specs {
				impSpec, ok := rawSpec.(*ast.ImportSpec)
				if !ok {
					continue
				}
				local := importLocalName(impSpec)
				rawTrimmed := ""
				if impSpec.Path != nil {
					rawTrimmed = path.Base(strings.Trim(impSpec.Path.Value, `"`))
				}
				if (local != "" && refPkgs[local]) || (rawTrimmed != "" && refPkgs[rawTrimmed]) {
					usedSpecs = append(usedSpecs, impSpec)
				}
			}
			if len(usedSpecs) > 0 {
				impCopy := *impDecl
				impCopy.Specs = usedSpecs
				finalDecls = append(finalDecls, &impCopy)
			}
		}
	}
	finalDecls = append(finalDecls, keptDecls...)

	skeletonFile := &ast.File{
		Name:  file.Name,
		Decls: finalDecls,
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
	case *ast.ArrayType:
		return isExportedTypeExpr(t.Elt)
	case *ast.MapType:
		return isExportedTypeExpr(t.Key) && isExportedTypeExpr(t.Value)
	case *ast.ChanType:
		return isExportedTypeExpr(t.Value)
	default:
		return false
	}
}

type guardedPatcher struct {
	inner          workbench.Patcher
	formatImports  bool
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
		formatImports:  p.formatImports,
		validateWrite:  p.validateWrite,
		validateRemove: p.validateRemove,
	}, llmOutput)
}

type guardedWorkspace struct {
	workbench.FileWorkspace
	formatImports  bool
	validateWrite  func(cleanPath string, data []byte) error
	validateRemove func(cleanPath string) error
}

func (w *guardedWorkspace) WriteFile(ctx context.Context, filePath string, data []byte) error {
	cleanPath := filepath.ToSlash(filepath.Clean(strings.TrimSpace(filePath)))
	if w.validateWrite != nil {
		if err := w.validateWrite(cleanPath, data); err != nil {
			return err
		}
	}
	out := data
	if w.formatImports {
		out = formatGoSourceHook(ctx, w.FileWorkspace, cleanPath, data)
	}
	return w.FileWorkspace.WriteFile(ctx, filePath, out)
}

func (w *guardedWorkspace) RemoveFile(ctx context.Context, filePath string) error {
	cleanPath := filepath.ToSlash(filepath.Clean(strings.TrimSpace(filePath)))
	if w.validateRemove != nil {
		if err := w.validateRemove(cleanPath); err != nil {
			return err
		}
	}
	return w.FileWorkspace.RemoveFile(ctx, filePath)
}
