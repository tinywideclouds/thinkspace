package golang

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"slices"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
	"golang.org/x/tools/imports"
)

func init() {
	thinkstate.DefaultPatcherRegistry().Register(thinkstate.PatchFormatASTJSON, func(instructions string) workbench.Patcher {
		return NewGoASTPatcher(instructions, false)
	})
}

// formatGoSourceHook runs goimports on .go files written to any FileWorkspace, falling back
// gracefully to raw bytes on syntax errors so the compiler verifier reports exact diagnostics.
func formatGoSourceHook(ctx context.Context, fs workbench.FileWorkspace, cleanPath string, data []byte) []byte {
	if !strings.HasSuffix(cleanPath, ".go") {
		return data
	}
	targetPath := cleanPath
	if fs != nil {
		if resolved := fs.ResolvePath(cleanPath); resolved != "" {
			targetPath = resolved
		}
	}
	formatted, err := imports.Process(targetPath, data, nil)
	if err != nil {
		slog.WarnContext(ctx, "goimports formatting skipped due to parse error; writing raw source", "file", cleanPath, "error", err)
		return data
	}
	return formatted
}

type GoASTPatcher struct {
	instructions  string
	formatImports bool
}

func NewGoASTPatcher(instructions string, formatImports bool) *GoASTPatcher {
	return &GoASTPatcher{
		instructions:  instructions,
		formatImports: formatImports,
	}
}

func (p *GoASTPatcher) SystemInstructions() string {
	return p.instructions
}

type PatchRequest struct {
	File   string `json:"file"`
	Action string `json:"action"`
	Name   string `json:"name,omitempty"`
	Code   string `json:"code"`
}

func (p *GoASTPatcher) Apply(ctx context.Context, fs workbench.FileWorkspace, llmOutput string) error {
	if fs == nil {
		return fmt.Errorf("target file workspace is nil")
	}

	cleanedOutput := llmOutput
	if healed, modified := llm.DefaultJSONHealer().Heal(llmOutput); modified {
		cleanedOutput = healed
	}

	var payload struct {
		Patches []PatchRequest `json:"patches"`
	}

	if err := json.Unmarshal([]byte(cleanedOutput), &payload); err != nil {
		return fmt.Errorf("invalid patch JSON: %w", err)
	}

	for _, patch := range payload.Patches {
		rawPath := strings.TrimSpace(patch.File)
		if rawPath == "" {
			return fmt.Errorf("patch entry is missing target file path")
		}

		cleanPath, sanitizeErr := workbench.SanitizeRelativePath(rawPath)
		if sanitizeErr != nil || cleanPath == "" {
			return fmt.Errorf("invalid or escaping target file path %q: %w", patch.File, sanitizeErr)
		}

		args := []any{"action", patch.Action, "file", cleanPath}
		if patch.Name != "" {
			args = append(args, "name", patch.Name)
		}
		slog.InfoContext(ctx, "applied AST patch", args...)

		switch patch.Action {
		case "full_replace":
			if err := p.writeFile(ctx, fs, cleanPath, []byte(patch.Code)); err != nil {
				return err
			}

		case "add_code":
			src, err := fs.ReadFile(ctx, cleanPath)
			if err != nil {
				return fmt.Errorf("cannot patch missing file %s (use full_replace to create new files): %w", cleanPath, err)
			}
			combined := append(slices.Clone(src), []byte("\n\n"+patch.Code)...)
			if err := p.writeFile(ctx, fs, cleanPath, combined); err != nil {
				return err
			}

		case "replace_function":
			src, err := fs.ReadFile(ctx, cleanPath)
			if err != nil {
				return fmt.Errorf("cannot patch missing file %s (use full_replace to create new files): %w", cleanPath, err)
			}
			newSrc, err := p.replaceFunctionAST(src, patch.Name, patch.Code)
			if err != nil {
				return fmt.Errorf("failed to apply AST patch to %s: %w", cleanPath, err)
			}
			if err := p.writeFile(ctx, fs, cleanPath, newSrc); err != nil {
				return err
			}

		default:
			return fmt.Errorf("unsupported patch action %q for file %s", patch.Action, cleanPath)
		}
	}

	return nil
}

func (p *GoASTPatcher) writeFile(ctx context.Context, fs workbench.FileWorkspace, cleanPath string, data []byte) error {
	out := data
	if p.formatImports {
		out = formatGoSourceHook(ctx, fs, cleanPath, data)
	}
	return fs.WriteFile(ctx, cleanPath, out)
}

func receiverBaseTypeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return receiverBaseTypeName(t.X)
	case *ast.IndexExpr:
		return receiverBaseTypeName(t.X)
	case *ast.IndexListExpr:
		return receiverBaseTypeName(t.X)
	default:
		return ""
	}
}

func funcDeclReceiverType(decl *ast.FuncDecl) string {
	if decl == nil || decl.Recv == nil || len(decl.Recv.List) == 0 {
		return ""
	}
	return receiverBaseTypeName(decl.Recv.List[0].Type)
}

// parseTargetFuncSelector extracts an optional receiver type and bare function name from
// either `patch.Name` (e.g. "Close", "Client.Close", "(*Client).Close") and/or `newCode`
// (`func (c *Client) Close() error { ... }`).
func parseTargetFuncSelector(rawName string, newCode string) (wantRecv string, hasExplicitRecv bool, wantFunc string) {
	trimmed := strings.TrimSpace(rawName)
	if dotIdx := strings.LastIndex(trimmed, "."); dotIdx != -1 {
		recvPart := strings.TrimSpace(trimmed[:dotIdx])
		recvPart = strings.Trim(recvPart, "()* ")
		if brackIdx := strings.IndexByte(recvPart, '['); brackIdx != -1 {
			recvPart = recvPart[:brackIdx]
		}
		wantFunc = strings.TrimSpace(trimmed[dotIdx+1:])
		if recvPart != "" {
			wantRecv = recvPart
			hasExplicitRecv = true
		}
	} else {
		wantFunc = trimmed
	}

	// Also inspect the replacement snippet's AST signature to disambiguate receiver types
	// when the caller only passed `name: "Close"` for `func (c *Client) Close()`.
	fset := token.NewFileSet()
	if snippetFile, err := parser.ParseFile(fset, "", "package p\n"+newCode, 0); err == nil {
		for _, d := range snippetFile.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Name != nil {
				if wantFunc == "" {
					wantFunc = fn.Name.Name
				}
				if !hasExplicitRecv && fn.Name.Name == wantFunc {
					wantRecv = funcDeclReceiverType(fn)
					hasExplicitRecv = true
				}
				break
			}
		}
	}

	return wantRecv, hasExplicitRecv, wantFunc
}

func (p *GoASTPatcher) replaceFunctionAST(src []byte, funcName string, newCode string) ([]byte, error) {
	wantRecv, hasExplicitRecv, targetName := parseTargetFuncSelector(funcName, newCode)
	if targetName == "" {
		return nil, fmt.Errorf("replace_function requires a non-empty function name")
	}

	fset := token.NewFileSet()
	node, err := parser.ParseFile(fset, "", src, parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("existing code has invalid syntax: %w", err)
	}

	type span struct {
		start int
		end   int
		recv  string
	}
	var exactMatches []span
	var nameOnlyMatches []span

	for _, d := range node.Decls {
		decl, ok := d.(*ast.FuncDecl)
		if !ok || decl.Name == nil || decl.Name.Name != targetName {
			continue
		}
		sp := span{
			start: fset.Position(decl.Pos()).Offset,
			end:   fset.Position(decl.End()).Offset,
			recv:  funcDeclReceiverType(decl),
		}
		nameOnlyMatches = append(nameOnlyMatches, sp)
		if hasExplicitRecv && sp.recv == wantRecv {
			exactMatches = append(exactMatches, sp)
		}
	}

	var chosen span
	switch {
	case len(exactMatches) == 1:
		chosen = exactMatches[0]
	case !hasExplicitRecv && len(nameOnlyMatches) == 1:
		chosen = nameOnlyMatches[0]
	case !hasExplicitRecv && len(nameOnlyMatches) > 1:
		return nil, fmt.Errorf("ambiguous replace_function target %q matches %d declarations; qualify receiver type (e.g. 'Type.%s')", targetName, len(nameOnlyMatches), targetName)
	default:
		if hasExplicitRecv && wantRecv != "" {
			return nil, fmt.Errorf("method '(%s).%s' not found in file", wantRecv, targetName)
		}
		return nil, fmt.Errorf("function '%s' not found in file", targetName)
	}

	var newSrc []byte
	newSrc = append(newSrc, src[:chosen.start]...)
	newSrc = append(newSrc, []byte(newCode)...)
	newSrc = append(newSrc, src[chosen.end:]...)

	return newSrc, nil
}
