package tools

type Registry struct {
	tools map[ToolName]Tool
}

func NewRegistry() *Registry {
	return &Registry{
		tools: make(map[ToolName]Tool),
	}
}

func (r *Registry) Register(tool Tool) {
	if r == nil || tool == nil {
		return
	}
	r.tools[tool.Name()] = tool
}

func (r *Registry) Get(name string) (Tool, bool) {
	if r == nil {
		return nil, false
	}
	tool, exists := r.tools[ToolName(name)]
	return tool, exists
}

func (r *Registry) GetScaffoldThinkState() (*ScaffoldThinkStateTool, bool) {
	t, ok := r.Get(string(ScaffoldThinkState))
	if !ok {
		return nil, false
	}
	typed, ok := t.(*ScaffoldThinkStateTool)
	return typed, ok
}

func (r *Registry) GetEscalateToArchitect() (*EscalateToArchitectTool, bool) {
	t, ok := r.Get(string(EscalateToArchitect))
	if !ok {
		return nil, false
	}
	typed, ok := t.(*EscalateToArchitectTool)
	return typed, ok
}

func (r *Registry) GetProposeChange() (*ProposeChangeTool, bool) {
	t, ok := r.Get(string(ProposeChange))
	if !ok {
		return nil, false
	}
	typed, ok := t.(*ProposeChangeTool)
	return typed, ok
}

func (r *Registry) GetProposeGuidedEpic() (*ProposeGuidedEpicTool, bool) {
	t, ok := r.Get(string(ProposeGuidedEpic))
	if !ok {
		return nil, false
	}
	typed, ok := t.(*ProposeGuidedEpicTool)
	return typed, ok
}

func (r *Registry) GetProposeEpic() (*ProposeEpicTool, bool) {
	t, ok := r.Get(string(ProposeEpic))
	if !ok {
		return nil, false
	}
	typed, ok := t.(*ProposeEpicTool)
	return typed, ok
}

func (r *Registry) GetInspectWorkspace() (*InspectWorkspaceTool, bool) {
	t, ok := r.Get(string(InspectWorkspace))
	if !ok {
		return nil, false
	}
	typed, ok := t.(*InspectWorkspaceTool)
	return typed, ok
}

func (r *Registry) GetQueryLens() (*QueryLensTool, bool) {
	t, ok := r.Get(string(QueryLens))
	if !ok {
		return nil, false
	}
	typed, ok := t.(*QueryLensTool)
	return typed, ok
}

func (r *Registry) GetCreateDigest() (*CreateDigestTool, bool) {
	t, ok := r.Get(string(CreateDigest))
	if !ok {
		return nil, false
	}
	typed, ok := t.(*CreateDigestTool)
	return typed, ok
}

func (r *Registry) GetAdjudicateWave() (*AdjudicateWaveTool, bool) {
	t, ok := r.Get(string(AdjudicateWave))
	if !ok {
		return nil, false
	}
	typed, ok := t.(*AdjudicateWaveTool)
	return typed, ok
}

func (r *Registry) GetAdjudicateChallenge() (*AdjudicateChallengeTool, bool) {
	t, ok := r.Get(string(AdjudicateChallenge))
	if !ok {
		return nil, false
	}
	typed, ok := t.(*AdjudicateChallengeTool)
	return typed, ok
}

func (r *Registry) GetUpdateFocusTags() (*UpdateFocusTagsTool, bool) {
	t, ok := r.Get(string(UpdateFocusTags))
	if !ok {
		return nil, false
	}
	typed, ok := t.(*UpdateFocusTagsTool)
	return typed, ok
}