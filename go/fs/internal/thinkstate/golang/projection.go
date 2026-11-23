package golang

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// ProjectCandidate extracts a Go AST structural summary (package name, type/func/method declarations,
// and clean source blocks) from materialized candidate files or raw JSON patch payloads.
func (s *ThinkState) ProjectCandidate(ctx context.Context, candidate thinkstate.CandidateSnapshot) (string, error) {
	if len(candidate.Files) > 0 {
		paths := make([]string, 0, len(candidate.Files))
		for p := range candidate.Files {
			paths = append(paths, p)
		}
		slices.Sort(paths)

		var sb strings.Builder
		for _, p := range paths {
			content := candidate.Files[p]
			if !strings.HasSuffix(p, ".go") {
				fmt.Fprintf(&sb, "#### File `%s`\n```%s\n%s\n```\n\n", p, fenceLangForPath(p), strings.TrimRight(content, "\n"))
				continue
			}

			pkgName, symbols := inspectGoFileAST(p, content)
			if pkgName != "" {
				fmt.Fprintf(&sb, "#### File `%s` (`package %s`)\n", p, pkgName)
			} else {
				fmt.Fprintf(&sb, "#### File `%s`\n", p)
			}
			if len(symbols) > 0 {
				sb.WriteString("Declared symbols: ")
				sb.WriteString(strings.Join(symbols, ", "))
				sb.WriteString("\n")
			}
			fmt.Fprintf(&sb, "```go\n%s\n```\n\n", strings.TrimRight(content, "\n"))
		}
		return strings.TrimSpace(sb.String()), nil
	}

	if strings.TrimSpace(candidate.RawPayload) != "" {
		return projectFromRawPayload(candidate.RawPayload), nil
	}

	if strings.TrimSpace(candidate.Diff) != "" {
		return fmt.Sprintf("```diff\n%s\n```", strings.TrimSpace(candidate.Diff)), nil
	}

	return "", nil
}

func fenceLangForPath(path string) string {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	switch ext {
	case "go", "mod", "sum", "md", "yaml", "yml", "json", "sh", "sql", "ts", "js", "html", "css":
		return ext
	default:
		return ""
	}
}

func inspectGoFileAST(filename string, src string) (pkgName string, symbols []string) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, parser.ParseComments)
	if err != nil {
		return "", nil
	}

	if file.Name != nil {
		pkgName = file.Name.Name
	}

	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			if d.Tok != token.TYPE {
				continue
			}
			for _, spec := range d.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				switch ts.Type.(type) {
				case *ast.StructType:
					symbols = append(symbols, fmt.Sprintf("`struct %s`", ts.Name.Name))
				case *ast.InterfaceType:
					symbols = append(symbols, fmt.Sprintf("`interface %s`", ts.Name.Name))
				default:
					symbols = append(symbols, fmt.Sprintf("`type %s`", ts.Name.Name))
				}
			}
		case *ast.FuncDecl:
			start := fset.Position(d.Pos()).Offset
			end := fset.Position(d.Type.End()).Offset
			if start >= 0 && end <= len(src) && start < end {
				sig := strings.Join(strings.Fields(src[start:end]), " ")
				symbols = append(symbols, fmt.Sprintf("`%s`", sig))
			}
		}
	}

	return pkgName, symbols
}

func projectFromRawPayload(rawOutput string) string {
	cleaned := rawOutput
	if healed, modified := llm.DefaultJSONHealer().Heal(rawOutput); modified {
		cleaned = healed
	}

	var payload struct {
		Thought string         `json:"thought"`
		Patches []PatchRequest `json:"patches"`
	}
	if err := json.Unmarshal([]byte(cleaned), &payload); err != nil {
		return strings.TrimSpace(rawOutput)
	}

	var sb strings.Builder
	if strings.TrimSpace(payload.Thought) != "" {
		sb.WriteString("Design Rationale: ")
		sb.WriteString(strings.TrimSpace(payload.Thought))
		sb.WriteString("\n\n")
	}

	for _, patch := range payload.Patches {
		fmt.Fprintf(&sb, "### %s (%s)\n", patch.File, patch.Action)
		if !strings.HasSuffix(patch.File, ".go") {
			sb.WriteString(patch.Code)
			sb.WriteString("\n\n")
			continue
		}

		sigSummary := summarizeGoSignatures(patch.Code)
		if sigSummary != "" {
			sb.WriteString(sigSummary)
		} else {
			sb.WriteString(patch.Code)
		}
		sb.WriteString("\n\n")
	}

	res := strings.TrimSpace(sb.String())
	if res == "" {
		return strings.TrimSpace(rawOutput)
	}
	return res
}

func summarizeGoSignatures(code string) string {
	fset := token.NewFileSet()
	src := code
	file, err := parser.ParseFile(fset, "", src, 0)
	if err != nil {
		src = "package snippet\n" + code
		file, err = parser.ParseFile(fset, "", src, 0)
		if err != nil {
			return ""
		}
	}

	var out strings.Builder
	if file.Name != nil && file.Name.Name != "snippet" {
		out.WriteString("package " + file.Name.Name + "\n")
	}

	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			if d.Tok == token.TYPE || d.Tok == token.CONST || d.Tok == token.VAR {
				start := fset.Position(d.Pos()).Offset
				end := fset.Position(d.End()).Offset
				if start >= 0 && end <= len(src) && start < end {
					out.WriteString(src[start:end])
					out.WriteString("\n")
				}
			}
		case *ast.FuncDecl:
			start := fset.Position(d.Pos()).Offset
			end := fset.Position(d.Type.End()).Offset
			if start >= 0 && end <= len(src) && start < end {
				out.WriteString(src[start:end])
				out.WriteString("\n")
			}
		}
	}

	return strings.TrimSpace(out.String())
}
