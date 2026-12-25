package golang

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

const (
	maxSymbolMapFileBytes  = 256 * 1024
	maxContractMembersShown = 8
)

type Mapbook struct{}

var _ thinkstate.TieredMapbook = (*Mapbook)(nil)

func NewMapbook() *Mapbook {
	return &Mapbook{}
}

type goModuleInfo struct {
	relRoot    string
	modulePath string
}

func parseGoModulePath(rawGoMod string) string {
	for _, line := range strings.Split(strings.ReplaceAll(rawGoMod, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "module ") {
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "module "))
			if idx := strings.Index(rest, "//"); idx != -1 {
				rest = strings.TrimSpace(rest[:idx])
			}
			fields := strings.Fields(rest)
			if len(fields) > 0 {
				return strings.Trim(fields[0], `"`)
			}
		}
	}
	return ""
}

func readModuleInfos(ctx context.Context, workspace workbench.WorkspaceFS, roots []string) []goModuleInfo {
	infos := make([]goModuleInfo, 0, len(roots))
	for _, relRoot := range roots {
		info := goModuleInfo{relRoot: relRoot}
		if workspace != nil {
			modFile := "go.mod"
			if relRoot != "." {
				modFile = relRoot + "/go.mod"
			}
			if raw, err := workspace.ReadFile(ctx, modFile); err == nil && len(raw) > 0 {
				info.modulePath = parseGoModulePath(string(raw))
			}
		}
		infos = append(infos, info)
	}
	return infos
}

func shouldIncludeInGoTree(slashPath string, root string) bool {
	if root != "." {
		if slashPath != root && !strings.HasPrefix(slashPath, root+"/") {
			return false
		}
	}

	relWithinRoot := slashPath
	if root != "." {
		if slashPath == root {
			return true
		}
		relWithinRoot = strings.TrimPrefix(slashPath, root+"/")
	}

	parts := strings.Split(relWithinRoot, "/")
	for _, seg := range parts {
		if seg == "chats" || seg == "vendor" || seg == "node_modules" || strings.HasPrefix(seg, ".") {
			return false
		}
	}
	return true
}

func compactExprText(fset *token.FileSet, src string, expr ast.Expr) string {
	if expr == nil || fset == nil {
		return ""
	}
	start := fset.Position(expr.Pos()).Offset
	end := fset.Position(expr.End()).Offset
	if start < 0 || end > len(src) || start >= end {
		return ""
	}
	return strings.Join(strings.Fields(src[start:end]), " ")
}

func summarizeExportedStructContract(fset *token.FileSet, src string, name string, st *ast.StructType) string {
	if st == nil || st.Fields == nil || len(st.Fields.List) == 0 {
		return fmt.Sprintf("`struct %s`", name)
	}

	var members []string
	totalExported := 0
	for _, field := range st.Fields.List {
		if exprReferencesUnexportedIdent(field.Type) {
			continue
		}
		typeStr := compactExprText(fset, src, field.Type)
		if typeStr == "" {
			continue
		}
		if len(field.Names) == 0 {
			if isExportedTypeExpr(field.Type) {
				totalExported++
				if len(members) < maxContractMembersShown {
					members = append(members, typeStr)
				}
			}
			continue
		}
		var expNames []string
		for _, ident := range field.Names {
			if ast.IsExported(ident.Name) {
				expNames = append(expNames, ident.Name)
			}
		}
		if len(expNames) > 0 {
			totalExported += len(expNames)
			if len(members) < maxContractMembersShown {
				members = append(members, fmt.Sprintf("%s %s", strings.Join(expNames, ", "), typeStr))
			}
		}
	}

	if len(members) == 0 {
		return fmt.Sprintf("`struct %s`", name)
	}
	if totalExported > len(members) {
		members = append(members, "...")
	}
	return fmt.Sprintf("`struct %s { %s }`", name, strings.Join(members, "; "))
}

func summarizeExportedInterfaceContract(fset *token.FileSet, src string, name string, iface *ast.InterfaceType) string {
	if iface == nil || iface.Methods == nil || len(iface.Methods.List) == 0 {
		return fmt.Sprintf("`interface %s`", name)
	}

	var methods []string
	totalExported := 0
	for _, method := range iface.Methods.List {
		if exprReferencesUnexportedIdent(method.Type) {
			continue
		}
		if len(method.Names) == 0 {
			if isExportedTypeExpr(method.Type) {
				if embedded := compactExprText(fset, src, method.Type); embedded != "" {
					totalExported++
					if len(methods) < maxContractMembersShown {
						methods = append(methods, embedded)
					}
				}
			}
			continue
		}
		fnType, isFn := method.Type.(*ast.FuncType)
		for _, ident := range method.Names {
			if !ast.IsExported(ident.Name) {
				continue
			}
			totalExported++
			if len(methods) >= maxContractMembersShown {
				continue
			}
			if isFn && fnType != nil {
				sigTail := strings.TrimPrefix(compactExprText(fset, src, fnType), "func")
				methods = append(methods, ident.Name+sigTail)
			} else if rawSig := compactExprText(fset, src, method.Type); rawSig != "" {
				methods = append(methods, ident.Name+" "+rawSig)
			}
		}
	}

	if len(methods) == 0 {
		return fmt.Sprintf("`interface %s`", name)
	}
	if totalExported > len(methods) {
		methods = append(methods, "...")
	}
	return fmt.Sprintf("`interface %s { %s }`", name, strings.Join(methods, "; "))
}

func extractExportedGoContractsAndImports(
	filename string,
	src string,
	modulePath string,
) (pkgName string, contracts []string, relevantImports []string) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, 0)
	if err != nil || file == nil || file.Name == nil {
		return "", nil, nil
	}
	pkgName = file.Name.Name

	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			if d.Tok != token.TYPE {
				continue
			}
			for _, rawSpec := range d.Specs {
				ts, ok := rawSpec.(*ast.TypeSpec)
				if !ok || ts.Name == nil || !ast.IsExported(ts.Name.Name) {
					continue
				}
				switch typed := ts.Type.(type) {
				case *ast.StructType:
					contracts = append(contracts, summarizeExportedStructContract(fset, src, ts.Name.Name, typed))
				case *ast.InterfaceType:
					contracts = append(contracts, summarizeExportedInterfaceContract(fset, src, ts.Name.Name, typed))
				default:
					if !exprReferencesUnexportedIdent(ts.Type) {
						contracts = append(contracts, fmt.Sprintf("`type %s`", ts.Name.Name))
					}
				}
			}

		case *ast.FuncDecl:
			if d.Name == nil {
				continue
			}
			isMainEntry := pkgName == "main" && d.Recv == nil && d.Name.Name == "main"
			if !isMainEntry {
				if !ast.IsExported(d.Name.Name) {
					continue
				}
				if d.Recv != nil && len(d.Recv.List) > 0 && !isExportedTypeExpr(d.Recv.List[0].Type) {
					continue
				}
			}
			start := fset.Position(d.Pos()).Offset
			end := fset.Position(d.Type.End()).Offset
			if start >= 0 && end <= len(src) && start < end {
				sig := strings.Join(strings.Fields(src[start:end]), " ")
				contracts = append(contracts, fmt.Sprintf("`%s`", sig))
			}
		}
	}

	seenImports := make(map[string]bool)
	modPrefix := ""
	if modulePath != "" {
		modPrefix = strings.TrimRight(modulePath, "/") + "/"
	}

	for _, imp := range file.Imports {
		if imp == nil || imp.Path == nil {
			continue
		}
		rawImp := strings.Trim(imp.Path.Value, `"`)
		if rawImp == "" {
			continue
		}
		if pkgName == "main" {
			display := rawImp
			if modPrefix != "" && strings.HasPrefix(rawImp, modPrefix) {
				display = strings.TrimPrefix(rawImp, modPrefix)
			}
			if !seenImports[display] {
				seenImports[display] = true
				relevantImports = append(relevantImports, display)
			}
			continue
		}
		// On library packages, record internal cross-package dependency edges within this module
		// so the Architect sees the true internal import DAG without standard-library noise.
		if modPrefix != "" && strings.HasPrefix(rawImp, modPrefix) {
			relPkg := strings.TrimPrefix(rawImp, modPrefix)
			if relPkg != "" && !seenImports[relPkg] {
				seenImports[relPkg] = true
				relevantImports = append(relevantImports, relPkg)
			}
		}
	}
	sort.Strings(relevantImports)
	return pkgName, contracts, relevantImports
}

func summarizeGoFileCompact(ctx context.Context, workspace workbench.WorkspaceFS, entry workbench.TreeEntry) string {
	if workspace == nil || entry.IsDir {
		return ""
	}
	if !strings.HasSuffix(entry.Path, ".go") || strings.HasSuffix(entry.Path, "_test.go") {
		return ""
	}
	if entry.SizeBytes > maxSymbolMapFileBytes {
		return ""
	}
	raw, err := workspace.ReadFile(ctx, entry.Path)
	if err != nil || len(raw) == 0 {
		return ""
	}
	fset := token.NewFileSet()
	file, parseErr := parser.ParseFile(fset, entry.Path, raw, parser.PackageClauseOnly)
	if parseErr != nil || file == nil || file.Name == nil || file.Name.Name == "" {
		return ""
	}
	return fmt.Sprintf(" [package %s]", file.Name.Name)
}

func summarizeGoFileFull(
	ctx context.Context,
	workspace workbench.WorkspaceFS,
	entry workbench.TreeEntry,
	modulePath string,
) string {
	if workspace == nil || entry.IsDir {
		return ""
	}
	if !strings.HasSuffix(entry.Path, ".go") || strings.HasSuffix(entry.Path, "_test.go") {
		return ""
	}
	if entry.SizeBytes > maxSymbolMapFileBytes {
		return ""
	}
	raw, err := workspace.ReadFile(ctx, entry.Path)
	if err != nil || len(raw) == 0 {
		return ""
	}
	pkgName, contracts, imports := extractExportedGoContractsAndImports(entry.Path, string(raw), modulePath)
	if pkgName == "" {
		return ""
	}

	var parts []string
	if len(contracts) > 0 {
		parts = append(parts, strings.Join(contracts, ", "))
	}
	if len(imports) > 0 {
		parts = append(parts, "imports: "+strings.Join(imports, ", "))
	}
	if len(parts) == 0 {
		return fmt.Sprintf(" [package %s]", pkgName)
	}
	return fmt.Sprintf(" [package %s: %s]", pkgName, strings.Join(parts, " | "))
}

func (g *Mapbook) GenerateLayers(ctx context.Context, workspace workbench.WorkspaceFS) (map[thinkstate.MapbookLayer]string, error) {
	return g.GenerateLayersForTier(ctx, workspace, thinkstate.MapbookTierFull)
}

func (g *Mapbook) GenerateLayersForTier(
	ctx context.Context,
	workspace workbench.WorkspaceFS,
	tier thinkstate.MapbookTier,
) (map[thinkstate.MapbookLayer]string, error) {
	normTier := thinkstate.NormalizeMapbookTier(tier)
	if normTier == thinkstate.MapbookTierNone {
		return nil, nil
	}
	isCompact := normTier == thinkstate.MapbookTierCompact

	layers := make(map[thinkstate.MapbookLayer]string)

	var treeBuilder strings.Builder
	treeBuilder.WriteString("Directory Tree:\n")

	var moduleRoots []string
	var entries []workbench.TreeEntry
	if workspace != nil {
		var err error
		entries, err = workspace.ListTree(ctx)
		if err != nil {
			return nil, fmt.Errorf("listing workspace tree: %w", err)
		}

		sort.Slice(entries, func(i, j int) bool {
			return entries[i].Path < entries[j].Path
		})

		moduleRoots, err = thinkstate.DiscoverMarkerRoots(ctx, workspace, "go.mod")
		if err != nil {
			return nil, fmt.Errorf("discovering Go module roots: %w", err)
		}

		if len(moduleRoots) == 0 {
			for _, entry := range entries {
				cleanPath := strings.TrimPrefix(entry.Path, "./")
				if (entry.IsDir && cleanPath == "src") || strings.HasPrefix(cleanPath, "src/") {
					moduleRoots = []string{"src"}
					break
				}
			}
		}
	}

	modInfos := readModuleInfos(ctx, workspace, moduleRoots)

	walked := make(map[string]bool)
	for _, mod := range modInfos {
		for _, entry := range entries {
			if ctx != nil && ctx.Err() != nil {
				return nil, ctx.Err()
			}
			slashRel := strings.TrimPrefix(entry.Path, "./")
			if slashRel == "" || slashRel == "." || walked[slashRel] {
				continue
			}
			if !shouldIncludeInGoTree(slashRel, mod.relRoot) {
				continue
			}
			walked[slashRel] = true

			entry.Path = slashRel
			if entry.IsDir {
				fmt.Fprintf(&treeBuilder, "- %s/\n", slashRel)
			} else if isCompact {
				pkgTag := summarizeGoFileCompact(ctx, workspace, entry)
				fmt.Fprintf(&treeBuilder, "  - %s%s\n", slashRel, pkgTag)
			} else {
				symbolAnnotation := summarizeGoFileFull(ctx, workspace, entry, mod.modulePath)
				fmt.Fprintf(&treeBuilder, "  - %s%s\n", slashRel, symbolAnnotation)
			}
		}
	}

	layers[thinkstate.LayerStructural] = treeBuilder.String()

	var modSummaries []string
	for _, mod := range modInfos {
		if mod.modulePath != "" {
			modSummaries = append(modSummaries, fmt.Sprintf("%s (module %s)", mod.relRoot, mod.modulePath))
		} else {
			modSummaries = append(modSummaries, mod.relRoot)
		}
	}

	if len(moduleRoots) > 1 || (len(moduleRoots) == 1 && moduleRoots[0] != "src") {
		layers[thinkstate.LayerConceptual] = fmt.Sprintf("Architecture Rules: Go module roots discovered at [%s]. Keep new files scoped to their owning module root.", strings.Join(modSummaries, ", "))
	} else if len(modInfos) == 1 && modInfos[0].modulePath != "" {
		layers[thinkstate.LayerConceptual] = fmt.Sprintf("Architecture Rules: Standard Go project layout (`module %s` rooted at `src/`). All Go code must reside in the src/ directory.", modInfos[0].modulePath)
	} else {
		layers[thinkstate.LayerConceptual] = "Architecture Rules: Standard Go project layout. All Go code must reside in the src/ directory."
	}

	return layers, nil
}