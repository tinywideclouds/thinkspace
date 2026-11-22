package golang

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/llm"
)

// ProjectCandidate extracts a compact structural AST summary (package, imports, and type/func/method
// declarations) from a candidate's JSON patch payload for Manager review and synthesis.
func (s *ThinkState) ProjectCandidate(ctx context.Context, rawOutput string) (string, error) {
	cleaned := rawOutput
	if healed, modified := llm.DefaultJSONHealer().Heal(rawOutput); modified {
		cleaned = healed
	}

	var payload struct {
		Thought string         `json:"thought"`
		Patches []PatchRequest `json:"patches"`
	}
	if err := json.Unmarshal([]byte(cleaned), &payload); err != nil {
		return rawOutput, nil
	}

	var sb strings.Builder
	if strings.TrimSpace(payload.Thought) != "" {
		sb.WriteString("Design Rationale: ")
		sb.WriteString(strings.TrimSpace(payload.Thought))
		sb.WriteString("\n\n")
	}

	for _, patch := range payload.Patches {
		sb.WriteString(fmt.Sprintf("### %s (%s)\n", patch.File, patch.Action))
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
		return rawOutput, nil
	}
	return res, nil
}

func summarizeGoSignatures(code string) string {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", code, 0)
	if err != nil {
		// Partial snippet (e.g. replace_function): wrap in a synthetic package to extract signatures
		wrapped := "package snippet\n" + code
		file, err = parser.ParseFile(fset, "", wrapped, 0)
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
				src := code
				if file.Name != nil && file.Name.Name == "snippet" {
					src = "package snippet\n" + code
				}
				if start >= 0 && end <= len(src) && start < end {
					out.WriteString(src[start:end])
					out.WriteString("\n")
				}
			}
		case *ast.FuncDecl:
			start := fset.Position(d.Pos()).Offset
			end := fset.Position(d.Type.End()).Offset
			src := code
			if file.Name != nil && file.Name.Name == "snippet" {
				src = "package snippet\n" + code
			}
			if start >= 0 && end <= len(src) && start < end {
				out.WriteString(src[start:end])
				out.WriteString("\n")
			}
		}
	}

	return strings.TrimSpace(out.String())
}
