package golang

import (
	"bytes"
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
	Code   string `json:"code,omitempty"`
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

		case "replace_symbol", "replace_function", "replace_type":
			src, err := fs.ReadFile(ctx, cleanPath)
			if err != nil {
				return fmt.Errorf("cannot patch missing file %s (use full_replace to create new files): %w", cleanPath, err)
			}
			newSrc, err := p.replaceSymbolAST(src, patch.Name, patch.Code)
			if err != nil {
				return fmt.Errorf("failed to apply AST patch to %s: %w", cleanPath, err)
			}
			if err := p.writeFile(ctx, fs, cleanPath, newSrc); err != nil {
				return err
			}

		case "delete_symbol":
			src, err := fs.ReadFile(ctx, cleanPath)
			if err != nil {
				return fmt.Errorf("cannot patch missing file %s: %w", cleanPath, err)
			}
			newSrc, err := p.deleteSymbolAST(src, patch.Name)
			if err != nil {
				return fmt.Errorf("failed to delete symbol in %s: %w", cleanPath, err)
			}
			if err := p.writeFile(ctx, fs, cleanPath, newSrc); err != nil {
				return err
			}

		case "delete_file":
			if err := fs.RemoveFile(ctx, cleanPath); err != nil {
				return fmt.Errorf("failed to delete file %s: %w", cleanPath, err)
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

// parseTargetSymbolSelector extracts an optional receiver type and bare symbol name from
// either `patch.Name` (e.g. "Close", "Client.Close", "(*Client).Close", "Config") and/or
// `newCode` (`func (c *Client) Close() error { ... }`, `type Config struct { ... }`).
func parseTargetSymbolSelector(rawName string, newCode string) (wantRecv string, hasExplicitRecv bool, wantName string) {
	trimmed := strings.TrimSpace(rawName)
	if dotIdx := strings.LastIndex(trimmed, "."); dotIdx != -1 {
		recvPart := strings.TrimSpace(trimmed[:dotIdx])
		recvPart = strings.Trim(recvPart, "()* ")
		if brackIdx := strings.IndexByte(recvPart, '['); brackIdx != -1 {
			recvPart = recvPart[:brackIdx]
		}
		wantName = strings.TrimSpace(trimmed[dotIdx+1:])
		if recvPart != "" {
			wantRecv = recvPart
			hasExplicitRecv = true
		}
	} else {
		wantName = trimmed
	}

	if strings.TrimSpace(newCode) == "" {
		return wantRecv, hasExplicitRecv, wantName
	}

	fset := token.NewFileSet()
	if snippetFile, err := parser.ParseFile(fset, "", "package p\n"+newCode, 0); err == nil {
		for _, d := range snippetFile.Decls {
			switch decl := d.(type) {
			case *ast.FuncDecl:
				if decl.Name == nil {
					continue
				}
				if wantName == "" {
					wantName = decl.Name.Name
				}
				if !hasExplicitRecv && decl.Name.Name == wantName {
					wantRecv = funcDeclReceiverType(decl)
					hasExplicitRecv = true
				}
				return wantRecv, hasExplicitRecv, wantName

			case *ast.GenDecl:
				if wantName != "" || len(decl.Specs) != 1 {
					continue
				}
				switch sp := decl.Specs[0].(type) {
				case *ast.TypeSpec:
					if sp.Name != nil {
						wantName = sp.Name.Name
						return wantRecv, hasExplicitRecv, wantName
					}
				case *ast.ValueSpec:
					if len(sp.Names) == 1 && sp.Names[0] != nil {
						wantName = sp.Names[0].Name
						return wantRecv, hasExplicitRecv, wantName
					}
				}
			}
		}
	}

	return wantRecv, hasExplicitRecv, wantName
}

type symbolSpan struct {
	start   int
	docPos  int
	end     int
	recv    string
	isGroup bool
}

func snippetStartsWithComment(code string) bool {
	trimmed := strings.TrimLeft(code, " \t\r\n")
	return strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*")
}

func locateTopLevelSymbolSpan(
	src []byte,
	wantRecv string,
	hasExplicitRecv bool,
	targetName string,
) (symbolSpan, error) {
	if targetName == "" {
		return symbolSpan{}, fmt.Errorf("symbol patch requires a non-empty symbol name")
	}

	fset := token.NewFileSet()
	node, err := parser.ParseFile(fset, "", src, parser.ParseComments)
	if err != nil {
		return symbolSpan{}, fmt.Errorf("existing code has invalid syntax: %w", err)
	}

	var exactMatches []symbolSpan
	var nameOnlyMatches []symbolSpan

	for _, d := range node.Decls {
		switch decl := d.(type) {
		case *ast.FuncDecl:
			if decl.Name == nil || decl.Name.Name != targetName {
				continue
			}
			docStart := fset.Position(decl.Pos()).Offset
			if decl.Doc != nil && fset.Position(decl.Doc.Pos()).Offset < docStart {
				docStart = fset.Position(decl.Doc.Pos()).Offset
			}
			sp := symbolSpan{
				start:  fset.Position(decl.Pos()).Offset,
				docPos: docStart,
				end:    fset.Position(decl.End()).Offset,
				recv:   funcDeclReceiverType(decl),
			}
			nameOnlyMatches = append(nameOnlyMatches, sp)
			if hasExplicitRecv && sp.recv == wantRecv {
				exactMatches = append(exactMatches, sp)
			}

		case *ast.GenDecl:
			if hasExplicitRecv && wantRecv != "" {
				continue
			}
			if decl.Tok != token.TYPE && decl.Tok != token.CONST && decl.Tok != token.VAR {
				continue
			}
			matchedInDecl := false
			multiNameSpec := false
			for _, rawSpec := range decl.Specs {
				switch sp := rawSpec.(type) {
				case *ast.TypeSpec:
					if sp.Name != nil && sp.Name.Name == targetName {
						matchedInDecl = true
					}
				case *ast.ValueSpec:
					for _, ident := range sp.Names {
						if ident != nil && ident.Name == targetName {
							matchedInDecl = true
							if len(sp.Names) > 1 {
								multiNameSpec = true
							}
						}
					}
				}
			}
			if !matchedInDecl {
				continue
			}
			docStart := fset.Position(decl.Pos()).Offset
			if decl.Doc != nil && fset.Position(decl.Doc.Pos()).Offset < docStart {
				docStart = fset.Position(decl.Doc.Pos()).Offset
			}
			sp := symbolSpan{
				start:   fset.Position(decl.Pos()).Offset,
				docPos:  docStart,
				end:     fset.Position(decl.End()).Offset,
				isGroup: len(decl.Specs) > 1 || multiNameSpec,
			}
			nameOnlyMatches = append(nameOnlyMatches, sp)
			if hasExplicitRecv && wantRecv == "" {
				exactMatches = append(exactMatches, sp)
			}
		}
	}

	var chosen symbolSpan
	switch {
	case len(exactMatches) == 1:
		chosen = exactMatches[0]
	case !hasExplicitRecv && len(nameOnlyMatches) == 1:
		chosen = nameOnlyMatches[0]
	case !hasExplicitRecv && len(nameOnlyMatches) > 1:
		return symbolSpan{}, fmt.Errorf("ambiguous symbol target %q matches %d declarations; qualify receiver type (e.g. 'Type.%s')", targetName, len(nameOnlyMatches), targetName)
	case len(exactMatches) > 1:
		return symbolSpan{}, fmt.Errorf("ambiguous symbol target %q matches %d declarations", targetName, len(exactMatches))
	default:
		if hasExplicitRecv && wantRecv != "" {
			return symbolSpan{}, fmt.Errorf("method '(%s).%s' not found in file", wantRecv, targetName)
		}
		return symbolSpan{}, fmt.Errorf("symbol '%s' not found in file", targetName)
	}

	if chosen.isGroup {
		return symbolSpan{}, fmt.Errorf("symbol %q belongs to a multi-declaration group (...); use full_replace or split standalone declarations before patching", targetName)
	}

	return chosen, nil
}

func (p *GoASTPatcher) replaceSymbolAST(src []byte, rawName string, newCode string) ([]byte, error) {
	if strings.TrimSpace(newCode) == "" {
		return nil, fmt.Errorf("replace_symbol requires non-empty replacement code (use delete_symbol to remove a declaration)")
	}
	wantRecv, hasExplicitRecv, targetName := parseTargetSymbolSelector(rawName, newCode)
	chosen, err := locateTopLevelSymbolSpan(src, wantRecv, hasExplicitRecv, targetName)
	if err != nil {
		return nil, err
	}

	replaceStart := chosen.start
	if snippetStartsWithComment(newCode) && chosen.docPos < replaceStart {
		replaceStart = chosen.docPos
	}

	var newSrc []byte
	newSrc = append(newSrc, src[:replaceStart]...)
	newSrc = append(newSrc, []byte(newCode)...)
	newSrc = append(newSrc, src[chosen.end:]...)
	return newSrc, nil
}

func (p *GoASTPatcher) deleteSymbolAST(src []byte, rawName string) ([]byte, error) {
	wantRecv, hasExplicitRecv, targetName := parseTargetSymbolSelector(rawName, "")
	chosen, err := locateTopLevelSymbolSpan(src, wantRecv, hasExplicitRecv, targetName)
	if err != nil {
		return nil, err
	}

	delStart := chosen.docPos
	delEnd := chosen.end
	for delEnd < len(src) && (src[delEnd] == '\r' || src[delEnd] == '\n') {
		delEnd++
	}

	var newSrc bytes.Buffer
	newSrc.Write(src[:delStart])
	if delStart > 0 && delEnd < len(src) && src[delStart-1] != '\n' {
		newSrc.WriteByte('\n')
	}
	newSrc.Write(src[delEnd:])
	return newSrc.Bytes(), nil
}