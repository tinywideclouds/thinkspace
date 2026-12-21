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

const maxSymbolMapFileBytes = 256 * 1024

type Mapbook struct{}

func NewMapbook() *Mapbook {
	return &Mapbook{}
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

// filterMapbookSymbols keeps exported API declarations (plus func main in package main)
// so conversational and planning roles see package contracts without private helper clutter.
func filterMapbookSymbols(pkgName string, symbols []string) []string {
	if len(symbols) == 0 {
		return nil
	}
	out := make([]string, 0, len(symbols))
	for _, rawSym := range symbols {
		trimmed := strings.Trim(rawSym, "`")
		if pkgName == "main" && strings.HasPrefix(trimmed, "func main(") {
			out = append(out, rawSym)
			continue
		}
		if isExportedSymbolSummary(trimmed) {
			out = append(out, rawSym)
		}
	}
	return out
}

func isExportedSymbolSummary(sym string) bool {
	for _, prefix := range []string{"struct ", "interface ", "type "} {
		if strings.HasPrefix(sym, prefix) {
			name := strings.TrimSpace(strings.TrimPrefix(sym, prefix))
			return name != "" && ast.IsExported(name)
		}
	}
	if strings.HasPrefix(sym, "func (") {
		closeIdx := strings.Index(sym, ")")
		if closeIdx == -1 || closeIdx+1 >= len(sym) {
			return false
		}
		recvPart := sym[len("func ("):closeIdx]
		recvFields := strings.Fields(recvPart)
		if len(recvFields) > 0 {
			recvType := strings.TrimLeft(recvFields[len(recvFields)-1], "*")
			if idx := strings.IndexByte(recvType, '['); idx != -1 {
				recvType = recvType[:idx]
			}
			if recvType != "" && !ast.IsExported(recvType) {
				return false
			}
		}
		rest := strings.TrimSpace(sym[closeIdx+1:])
		fnName := leadingIdentifier(rest)
		return fnName != "" && ast.IsExported(fnName)
	}
	if strings.HasPrefix(sym, "func ") {
		rest := strings.TrimSpace(strings.TrimPrefix(sym, "func "))
		fnName := leadingIdentifier(rest)
		return fnName != "" && ast.IsExported(fnName)
	}
	return false
}

func leadingIdentifier(s string) string {
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '(' || ch == '[' || ch == ' ' || ch == '\t' {
			return s[:i]
		}
	}
	return s
}

func extractMainImports(filename string, rawSrc string) []string {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, rawSrc, parser.ImportsOnly)
	if err != nil || file == nil || len(file.Imports) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(file.Imports))
	var imports []string
	for _, imp := range file.Imports {
		if imp.Path == nil {
			continue
		}
		val := strings.Trim(imp.Path.Value, `"`)
		if val != "" && !seen[val] {
			seen[val] = true
			imports = append(imports, val)
		}
	}
	sort.Strings(imports)
	return imports
}

func summarizeGoFileEntry(ctx context.Context, workspace workbench.WorkspaceFS, entry workbench.TreeEntry) string {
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
	src := string(raw)
	pkgName, allSymbols := inspectGoFileAST(entry.Path, src)
	if pkgName == "" {
		return ""
	}
	kept := filterMapbookSymbols(pkgName, allSymbols)

	var parts []string
	if len(kept) > 0 {
		parts = append(parts, strings.Join(kept, ", "))
	}
	if pkgName == "main" {
		if mainImports := extractMainImports(entry.Path, src); len(mainImports) > 0 {
			parts = append(parts, "imports: "+strings.Join(mainImports, ", "))
		}
	}
	if len(parts) == 0 {
		return fmt.Sprintf(" [package %s]", pkgName)
	}
	return fmt.Sprintf(" [package %s: %s]", pkgName, strings.Join(parts, " | "))
}

func (g *Mapbook) GenerateLayers(ctx context.Context, workspace workbench.WorkspaceFS) (map[thinkstate.MapbookLayer]string, error) {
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

	walked := make(map[string]bool)
	for _, relRoot := range moduleRoots {
		for _, entry := range entries {
			if ctx != nil && ctx.Err() != nil {
				return nil, ctx.Err()
			}
			slashRel := strings.TrimPrefix(entry.Path, "./")
			if slashRel == "" || slashRel == "." || walked[slashRel] {
				continue
			}
			if !shouldIncludeInGoTree(slashRel, relRoot) {
				continue
			}
			walked[slashRel] = true

			entry.Path = slashRel
			if entry.IsDir {
				fmt.Fprintf(&treeBuilder, "- %s/\n", slashRel)
			} else {
				symbolAnnotation := summarizeGoFileEntry(ctx, workspace, entry)
				fmt.Fprintf(&treeBuilder, "  - %s%s\n", slashRel, symbolAnnotation)
			}
		}
	}

	layers[thinkstate.LayerStructural] = treeBuilder.String()
	if len(moduleRoots) > 1 || (len(moduleRoots) == 1 && moduleRoots[0] != "src") {
		layers[thinkstate.LayerConceptual] = fmt.Sprintf("Architecture Rules: Go module roots discovered at [%s]. Keep new files scoped to their owning module root.", strings.Join(moduleRoots, ", "))
	} else {
		layers[thinkstate.LayerConceptual] = "Architecture Rules: Standard Go project layout. All Go code must reside in the src/ directory."
	}

	return layers, nil
}
