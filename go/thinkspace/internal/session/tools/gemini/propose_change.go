package gemini

import (
	"strings"

	"google.golang.org/genai"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func CompileProposeChange(tool *tools.ProposeChangeTool, config thinkstate.Config) *genai.FunctionDeclaration {
	description := tool.DefaultDescription()
	intention := "Concise, user-facing explanation of what work is being delegated."
	assignedTags := "Semantic tags categorizing this work (reuse existing tags from active context whenever applicable)."
	thinkStateDesc := "Optional ThinkState domain to execute this task in (e.g. 'golang', 'concept') without switching workspace mode; leave empty to use the active ThinkState or mounted repo inference."
	executionModeDesc := "How sub-agents relate: 'direct' (1 agent, single or multiple files, skips fan-in/synthesis), 'collaborative' (2+ agents on disjoint target_files mechanically merged without LLM synthesis), or 'competitive' (2+ agents exploring competing approaches to the same problem with strategy/synthesis)."
	agentCount := "Number of sub-agents (1 for 'direct'; 2 or more for 'collaborative' or 'competitive')."
	agentInstructions := "Optional per-agent instructions (include per-task target_files when using 'collaborative' on disjoint files, or distinct approaches when using 'competitive')."
	contextDigest := "Distilled background, verified findings, source material, and constraints from your reasoning so the sub-agent can execute directly without re-deriving them."
	instruction := "Concise, directive instructions specifying the exact file path(s) and how to structure or apply the material in context_digest (do not repeat the full target file verbatim here)."
	targetFiles := "Optional list of existing file paths from the Mapbook whose full contents the worker should read before making changes."

	pcCfg := config.Roles.Manager.Tools.ProposeChange
	if pcCfg.Description != "" {
		description = pcCfg.Description
	}
	if pcCfg.IntentionDescription != "" {
		intention = pcCfg.IntentionDescription
	}
	if pcCfg.AssignedTagsDescription != "" {
		assignedTags = pcCfg.AssignedTagsDescription
	}
	if pcCfg.AgentCountDescription != "" {
		agentCount = pcCfg.AgentCountDescription
	}
	if pcCfg.ContextDigestDescription != "" {
		contextDigest = pcCfg.ContextDigestDescription
	}
	if pcCfg.InstructionDescription != "" {
		instruction = pcCfg.InstructionDescription
	}
	if pcCfg.TargetFilesDescription != "" {
		targetFiles = pcCfg.TargetFilesDescription
	}

	requireThinkState := tool != nil &&
		strings.EqualFold(tool.ActiveThinkState(), "intake") &&
		len(tool.ValidStates()) > 0
	if requireThinkState {
		thinkStateDesc = "Required target ThinkState domain to execute this file-writing task in (e.g. 'concept' for Markdown documents, or a registered language toolchain such as 'golang' or 'typescript'). 'intake' cannot execute file-writing workers directly."
	}

	thinkStateSchema := &genai.Schema{
		Type:        genai.TypeString,
		Description: thinkStateDesc,
	}
	if tool != nil {
		if valid := tool.ValidStates(); len(valid) > 0 {
			thinkStateSchema.Enum = valid
		}
	}

	maxAgents := pcCfg.MaxAgents
	if tool != nil && tool.MaxAgents() > 0 {
		maxAgents = tool.MaxAgents()
	}

	props := map[string]*genai.Schema{
		tools.Intention: {
			Type:        genai.TypeString,
			Description: intention,
		},
		tools.AssignedTags: {
			Type:        genai.TypeArray,
			Items:       &genai.Schema{Type: genai.TypeString},
			Description: assignedTags,
		},
		tools.ActionThinkState: thinkStateSchema,
		tools.Instruction: {
			Type:        genai.TypeString,
			Description: instruction,
		},
		tools.ContextDigest: {
			Type:        genai.TypeString,
			Description: contextDigest,
		},
		tools.TargetFiles: {
			Type:        genai.TypeArray,
			Items:       &genai.Schema{Type: genai.TypeString},
			Description: targetFiles,
		},
	}

	required := []string{tools.Intention, tools.AssignedTags, tools.ContextDigest}
	if requireThinkState {
		required = append(required, tools.ActionThinkState)
	}

	if maxAgents == 1 {
		required = append(required, tools.Instruction)
		return &genai.FunctionDeclaration{
			Name:        tool.Name().String(),
			Description: description,
			Parameters: &genai.Schema{
				Type:       genai.TypeObject,
				Properties: props,
				Required:   required,
			},
		}
	}

	props[tools.ExecutionModeArg] = &genai.Schema{
		Type: genai.TypeString,
		Enum: []string{
			string(flows.ExecutionModeDirect),
			string(flows.ExecutionModeCollaborative),
			string(flows.ExecutionModeCompetitive),
		},
		Description: executionModeDesc,
	}
	props[tools.AgentCount] = &genai.Schema{
		Type:        genai.TypeInteger,
		Description: agentCount,
	}
	props[tools.AgentInstructions] = &genai.Schema{
		Type:        genai.TypeArray,
		Description: agentInstructions,
		Items: &genai.Schema{
			Type: genai.TypeObject,
			Properties: map[string]*genai.Schema{
				tools.Approach: {
					Type:        genai.TypeString,
					Description: "Short label identifying this task or approach.",
				},
				tools.Instruction: {
					Type:        genai.TypeString,
					Description: "Concise, directive instructions for this worker.",
				},
				tools.TargetFiles: {
					Type:        genai.TypeArray,
					Items:       &genai.Schema{Type: genai.TypeString},
					Description: "Optional disjoint target file paths assigned specifically to this worker.",
				},
			},
			Required: []string{tools.Approach, tools.Instruction},
		},
	}

	return &genai.FunctionDeclaration{
		Name:        tool.Name().String(),
		Description: description,
		Parameters: &genai.Schema{
			Type:       genai.TypeObject,
			Properties: props,
			Required:   required,
		},
	}
}