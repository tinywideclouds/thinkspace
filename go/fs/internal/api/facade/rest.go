package facade

import (
	"sort"
	"strings"
	"time"

	"uuid"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type SpaceShortcutsCatalog struct {
	ThinkState                string
	HasChatRole               bool
	SupportsChallenge         bool
	DefaultChallengeTrigger   string
	DefaultChallengeRetention string
	Shortcuts                 []thinkstate.ShortcutConfig
	Commands                  []flows.SlashCommand
}

type PatchDigestInput struct {
	IsSticky *bool
	Title    *string
}

type PinEventInput struct {
	PinUI      *bool
	PinContext *bool
}

func MarshalRESTAppConfig(cfg thinkspace.AppConfig) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.AppConfig{
		SupportedThinkStates: append([]string(nil), cfg.SupportedThinkStates...),
	})
}

func UnmarshalRESTAppConfig(data []byte) (thinkspace.AppConfig, error) {
	var msg pb.AppConfig
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return thinkspace.AppConfig{}, err
	}
	return thinkspace.AppConfig{
		SupportedThinkStates: append([]string(nil), msg.SupportedThinkStates...),
	}, nil
}

func mapRepoMountToProto(m workbench.RepoMount) *pb.RepoMount {
	return &pb.RepoMount{
		Name:          m.Name,
		RepoUrl:       m.RepoURL,
		DefaultBranch: m.DefaultBranch,
		ThinkState:    m.ThinkState,
	}
}

func mapRepoMountFromProto(m *pb.RepoMount) workbench.RepoMount {
	if m == nil {
		return workbench.RepoMount{}
	}
	return workbench.RepoMount{
		Name:          m.Name,
		RepoURL:       m.RepoUrl,
		DefaultBranch: m.DefaultBranch,
		ThinkState:    m.ThinkState,
	}
}

func MarshalRESTRepoMount(m workbench.RepoMount) ([]byte, error) {
	return protoMarshaler.Marshal(mapRepoMountToProto(m))
}

func UnmarshalRESTRepoMount(data []byte) (workbench.RepoMount, error) {
	var msg pb.RepoMount
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return workbench.RepoMount{}, err
	}
	return mapRepoMountFromProto(&msg), nil
}

func MarshalRESTRepoMountList(repos []workbench.RepoMount) ([]byte, error) {
	pbRepos := make([]*pb.RepoMount, 0, len(repos))
	for _, r := range repos {
		pbRepos = append(pbRepos, mapRepoMountToProto(r))
	}
	return protoMarshaler.Marshal(&pb.RepoMountList{Repos: pbRepos})
}

func UnmarshalRESTRepoMountList(data []byte) ([]workbench.RepoMount, error) {
	var msg pb.RepoMountList
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return nil, err
	}
	out := make([]workbench.RepoMount, 0, len(msg.Repos))
	for _, r := range msg.Repos {
		out = append(out, mapRepoMountFromProto(r))
	}
	return out, nil
}

func mapChatMetaToProto(m thinkspace.ChatMeta) *pb.ChatMeta {
	createdAt := ""
	if !m.CreatedAt.IsZero() {
		createdAt = m.CreatedAt.UTC().Format(time.RFC3339)
	}
	return &pb.ChatMeta{
		Id:               m.ID,
		Name:             m.Name,
		CreatedAt:        createdAt,
		ActiveThinkState: m.ActiveThinkState,
		ActiveBranch:     m.ActiveBranch,
	}
}

func mapChatMetaFromProto(m *pb.ChatMeta) thinkspace.ChatMeta {
	if m == nil {
		return thinkspace.ChatMeta{}
	}
	var createdAt time.Time
	if m.CreatedAt != "" {
		if parsed, err := time.Parse(time.RFC3339, m.CreatedAt); err == nil {
			createdAt = parsed
		}
	}
	return thinkspace.ChatMeta{
		ID:               m.Id,
		Name:             m.Name,
		CreatedAt:        createdAt,
		ActiveThinkState: m.ActiveThinkState,
		ActiveBranch:     m.ActiveBranch,
	}
}

func MarshalRESTChatMeta(m thinkspace.ChatMeta) ([]byte, error) {
	return protoMarshaler.Marshal(mapChatMetaToProto(m))
}

func UnmarshalRESTChatMeta(data []byte) (thinkspace.ChatMeta, error) {
	var msg pb.ChatMeta
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return thinkspace.ChatMeta{}, err
	}
	return mapChatMetaFromProto(&msg), nil
}

func MarshalRESTChatMetaList(chats []thinkspace.ChatMeta) ([]byte, error) {
	pbChats := make([]*pb.ChatMeta, 0, len(chats))
	for _, c := range chats {
		pbChats = append(pbChats, mapChatMetaToProto(c))
	}
	return protoMarshaler.Marshal(&pb.ChatMetaList{Chats: pbChats})
}

func UnmarshalRESTChatMetaList(data []byte) ([]thinkspace.ChatMeta, error) {
	var msg pb.ChatMetaList
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return nil, err
	}
	out := make([]thinkspace.ChatMeta, 0, len(msg.Chats))
	for _, c := range msg.Chats {
		out = append(out, mapChatMetaFromProto(c))
	}
	return out, nil
}

func UnmarshalRESTCreateChatRequest(data []byte) (string, error) {
	if len(strings.TrimSpace(string(data))) == 0 {
		return "", nil
	}
	var msg pb.CreateChatRequest
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return "", err
	}
	return msg.Name, nil
}

func MarshalRESTSpaceSettings(s thinkspace.SpaceSettings) ([]byte, error) {
	msg := &pb.SpaceSettings{
		ReviewPolicy: &pb.ReviewPolicySettings{
			Active:         s.ReviewPolicy.Active,
			MinTokens:      int32(s.ReviewPolicy.MinTokens),
			IncludePersona: s.ReviewPolicy.IncludePersona,
		},
		WorkerReviewPolicy: &pb.ReviewPolicySettings{
			Active:         s.WorkerReviewPolicy.Active,
			MinTokens:      int32(s.WorkerReviewPolicy.MinTokens),
			IncludePersona: s.WorkerReviewPolicy.IncludePersona,
		},
		Bundle: &pb.BundleSettings{
			MaxWorkingMemoryEvents: int32(s.Bundle.MaxWorkingMemoryEvents),
			IncludeMapbookOnBoot:   s.Bundle.IncludeMapbookOnBoot,
		},
		LlmFallback: &pb.LLMFallbackSettings{
			Disabled: s.LLMFallback.Disabled,
			Policy:   mapLlmFallbackPolicyToProto(s.LLMFallback.Policy),
			Until:    s.LLMFallback.Until,
		},
		AllowGuidedEpic:           s.AllowGuidedEpic,
		AllowAgenticEpic:          s.AllowAgenticEpic,
		GuidedAutoContinueSeconds: int32(s.GuidedAutoContinueSeconds),
		ChallengeTrigger:          mapChallengeTriggerToProto(s.ChallengeTrigger),
		ChallengeRetention:        mapChallengeRetentionToProto(s.ChallengeRetention),
		ImagePolicy:               mapImagePolicyToProto(s.ImagePolicy),
	}
	return protoMarshaler.Marshal(msg)
}

func UnmarshalRESTSpaceSettings(data []byte) (thinkspace.SpaceSettings, error) {
	var msg pb.SpaceSettings
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return thinkspace.SpaceSettings{}, err
	}
	var out thinkspace.SpaceSettings
	if msg.ReviewPolicy != nil {
		out.ReviewPolicy = thinkspace.ReviewPolicySettings{
			Active:         msg.ReviewPolicy.Active,
			MinTokens:      int(msg.ReviewPolicy.MinTokens),
			IncludePersona: msg.ReviewPolicy.IncludePersona,
		}
	}
	if msg.WorkerReviewPolicy != nil {
		out.WorkerReviewPolicy = thinkspace.ReviewPolicySettings{
			Active:         msg.WorkerReviewPolicy.Active,
			MinTokens:      int(msg.WorkerReviewPolicy.MinTokens),
			IncludePersona: msg.WorkerReviewPolicy.IncludePersona,
		}
	}
	if msg.Bundle != nil {
		out.Bundle = thinkspace.BundleSettings{
			MaxWorkingMemoryEvents: int(msg.Bundle.MaxWorkingMemoryEvents),
			IncludeMapbookOnBoot:   msg.Bundle.IncludeMapbookOnBoot,
		}
	}
	if msg.LlmFallback != nil {
		out.LLMFallback = thinkspace.LLMFallbackSettings{
			Disabled: msg.LlmFallback.Disabled,
			Policy:   mapLlmFallbackPolicyFromProto(msg.LlmFallback.Policy),
			Until:    msg.LlmFallback.Until,
		}
	}
	out.AllowGuidedEpic = msg.AllowGuidedEpic
	out.AllowAgenticEpic = msg.AllowAgenticEpic
	out.GuidedAutoContinueSeconds = int(msg.GuidedAutoContinueSeconds)
	out.ChallengeTrigger = mapChallengeTriggerFromProto(msg.ChallengeTrigger)
	out.ChallengeRetention = mapChallengeRetentionFromProto(msg.ChallengeRetention)
	out.ImagePolicy = mapImagePolicyFromProto(msg.ImagePolicy)
	return out, nil
}

func MarshalRESTSpaceShortcuts(cat SpaceShortcutsCatalog) ([]byte, error) {
	pbShortcuts := make([]*pb.ThinkStateShortcut, 0, len(cat.Shortcuts))
	for _, sc := range cat.Shortcuts {
		pbShortcuts = append(pbShortcuts, &pb.ThinkStateShortcut{
			Id:          sc.ID,
			Slash:       sc.Slash,
			Label:       sc.Label,
			Description: sc.Description,
			Role:        sc.Role,
			Flow:        sc.Flow,
			Prompt:      sc.Prompt,
		})
	}

	pbCommands := make([]*pb.ComposerCommand, 0, len(cat.Commands))
	for _, cmd := range cat.Commands {
		pbCommands = append(pbCommands, &pb.ComposerCommand{
			Id:          cmd.ID,
			Slash:       cmd.Slash,
			Aliases:     append([]string(nil), cmd.Aliases...),
			Label:       cmd.Label,
			Description: cmd.Description,
			Placeholder: cmd.Placeholder,
			Kind:        mapComposerCommandKindToProto(cmd.Kind),
			Role:        cmd.RoleOverride,
			Flow:        cmd.FlowOverride,
			Prompt:      cmd.Prompt,
			RequireArg:  cmd.RequireArg,
		})
	}

	return protoMarshaler.Marshal(&pb.SpaceShortcutsCatalog{
		ThinkState:                cat.ThinkState,
		HasChatRole:               cat.HasChatRole,
		SupportsChallenge:         cat.SupportsChallenge,
		DefaultChallengeTrigger:   mapChallengeTriggerToProto(cat.DefaultChallengeTrigger),
		DefaultChallengeRetention: mapChallengeRetentionToProto(cat.DefaultChallengeRetention),
		Shortcuts:                 pbShortcuts,
		Commands:                  pbCommands,
	})
}

func UnmarshalRESTSpaceShortcuts(data []byte) (SpaceShortcutsCatalog, error) {
	var msg pb.SpaceShortcutsCatalog
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return SpaceShortcutsCatalog{}, err
	}
	shortcuts := make([]thinkstate.ShortcutConfig, 0, len(msg.Shortcuts))
	for _, sc := range msg.Shortcuts {
		if sc == nil {
			continue
		}
		shortcuts = append(shortcuts, thinkstate.ShortcutConfig{
			ID:          sc.Id,
			Slash:       sc.Slash,
			Label:       sc.Label,
			Description: sc.Description,
			Role:        sc.Role,
			Flow:        sc.Flow,
			Prompt:      sc.Prompt,
		})
	}
	commands := make([]flows.SlashCommand, 0, len(msg.Commands))
	for _, cmd := range msg.Commands {
		if cmd == nil {
			continue
		}
		commands = append(commands, flows.SlashCommand{
			ID:           cmd.Id,
			Slash:        cmd.Slash,
			Aliases:      append([]string(nil), cmd.Aliases...),
			Label:        cmd.Label,
			Description:  cmd.Description,
			Placeholder:  cmd.Placeholder,
			Kind:         mapComposerCommandKindFromProto(cmd.Kind),
			RoleOverride: cmd.Role,
			FlowOverride: cmd.Flow,
			Prompt:       cmd.Prompt,
			RequireArg:   cmd.RequireArg,
		})
	}
	return SpaceShortcutsCatalog{
		ThinkState:                msg.ThinkState,
		HasChatRole:               msg.HasChatRole,
		SupportsChallenge:         msg.SupportsChallenge,
		DefaultChallengeTrigger:   mapChallengeTriggerFromProto(msg.DefaultChallengeTrigger),
		DefaultChallengeRetention: mapChallengeRetentionFromProto(msg.DefaultChallengeRetention),
		Shortcuts:                 shortcuts,
		Commands:                  commands,
	}, nil
}

func MarshalRESTGraphEventsForTrack(nodes []thinkgraph.Node, activeMainTrack string) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.GraphEventList{
		Events: ProjectEventsForTrack(nodes, activeMainTrack),
	})
}

func MarshalRESTGraphEvents(nodes []thinkgraph.Node) ([]byte, error) {
	return MarshalRESTGraphEventsForTrack(nodes, "")
}

func mapDigestMetaToProto(d thinkgraph.DigestMeta) *pb.DigestMeta {
	summarized := make([]string, 0, len(d.SummarizedEvents))
	for _, id := range d.SummarizedEvents {
		if id != uuid.Nil() {
			summarized = append(summarized, id.String())
		}
	}
	return &pb.DigestMeta{
		Id:               d.ID.String(),
		Kind:             mapDigestKindToProto(d.EffectiveKind()),
		Title:            d.Title,
		Summary:          d.Summary,
		IsSticky:         d.IsSticky,
		Tags:             append([]string(nil), d.Tags...),
		SummarizedEvents: summarized,
	}
}

func MarshalRESTDigestMeta(d thinkgraph.DigestMeta) ([]byte, error) {
	return protoMarshaler.Marshal(mapDigestMetaToProto(d))
}

func MarshalRESTDigestList(digests []thinkgraph.DigestMeta) ([]byte, error) {
	pbDigests := make([]*pb.DigestMeta, 0, len(digests))
	for _, d := range digests {
		pbDigests = append(pbDigests, mapDigestMetaToProto(d))
	}
	return protoMarshaler.Marshal(&pb.DigestList{Digests: pbDigests})
}

func UnmarshalRESTPatchDigestRequest(data []byte) (PatchDigestInput, error) {
	var msg pb.PatchDigestRequest
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return PatchDigestInput{}, err
	}
	return PatchDigestInput{
		IsSticky: msg.IsSticky,
		Title:    msg.Title,
	}, nil
}

func UnmarshalRESTPinEventRequest(data []byte) (PinEventInput, error) {
	var msg pb.PinEventRequest
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return PinEventInput{}, err
	}
	return PinEventInput{
		PinUI:      msg.PinUi,
		PinContext: msg.PinContext,
	}, nil
}

func UnmarshalRESTUpdateEventRequest(data []byte) (string, error) {
	var msg pb.UpdateEventRequest
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return "", err
	}
	return msg.Content, nil
}

func UnmarshalRESTDetachEventRequest(data []byte) (string, error) {
	if len(strings.TrimSpace(string(data))) == 0 {
		return "", nil
	}
	var msg pb.DetachEventRequest
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return "", err
	}
	return strings.TrimSpace(msg.Reason), nil
}

func mapSpaceContextToProto(sc thinkgraph.SpaceContext) *pb.SpaceContext {
	return &pb.SpaceContext{
		Id:      sc.ID.String(),
		Content: sc.Content,
		Tags:    append([]string(nil), sc.Tags...),
	}
}

func MarshalRESTSpaceContext(sc thinkgraph.SpaceContext) ([]byte, error) {
	return protoMarshaler.Marshal(mapSpaceContextToProto(sc))
}

func MarshalRESTSpaceContextList(contexts []thinkgraph.SpaceContext) ([]byte, error) {
	pbContexts := make([]*pb.SpaceContext, 0, len(contexts))
	for _, sc := range contexts {
		pbContexts = append(pbContexts, mapSpaceContextToProto(sc))
	}
	return protoMarshaler.Marshal(&pb.SpaceContextList{Contexts: pbContexts})
}

func UnmarshalRESTCreateSpaceContextRequest(data []byte) (content string, tags []string, err error) {
	var msg pb.CreateSpaceContextRequest
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return "", nil, err
	}
	return msg.Content, append([]string(nil), msg.Tags...), nil
}

func MarshalRESTLensResult(tag string, res thinkgraph.LensResult) ([]byte, error) {
	pbContexts := make([]*pb.SpaceContext, 0, len(res.SpaceContexts))
	for _, sc := range res.SpaceContexts {
		pbContexts = append(pbContexts, mapSpaceContextToProto(sc))
	}
	pbDigests := make([]*pb.DigestMeta, 0, len(res.Digests))
	for _, d := range res.Digests {
		pbDigests = append(pbDigests, mapDigestMetaToProto(d))
	}
	return protoMarshaler.Marshal(&pb.LensResult{
		Tag:           tag,
		SpaceContexts: pbContexts,
		Digests:       pbDigests,
		Events:        ProjectEvents(res.Nodes),
	})
}

func MarshalRESTWorkbenchStatus(st workbench.Status) ([]byte, error) {
	pbProposals := make([]*pb.ProposalRecord, 0, len(st.Proposals))
	for _, p := range st.Proposals {
		pbProposals = append(pbProposals, &pb.ProposalRecord{
			CandidateId: p.CandidateID,
			Status:      mapProposalStatusToProto(p.Status),
			CommitSha:   p.CommitSHA,
			Message:     p.Message,
		})
	}
	var heads map[string]string
	if len(st.Heads) > 0 {
		heads = make(map[string]string, len(st.Heads))
		for k, v := range st.Heads {
			heads[k] = v
		}
	}
	return protoMarshaler.Marshal(&pb.WorkbenchStatus{
		BaseBranch:         st.BaseBranch,
		CurrentRef:         st.CurrentRef,
		IsPreview:          st.IsPreview,
		PreviewCandidateId: st.PreviewCandidateID,
		Branches:           append([]string(nil), st.Branches...),
		ActiveCandidates:   append([]string(nil), st.ActiveCandidates...),
		Proposals:          pbProposals,
		Heads:              heads,
	})
}

func MarshalRESTWorkbenchTree(ref string, entries []workbench.TreeEntry) ([]byte, error) {
	pbEntries := make([]*pb.TreeEntry, 0, len(entries))
	for _, e := range entries {
		pbEntries = append(pbEntries, &pb.TreeEntry{
			Path:      e.Path,
			Name:      e.Name,
			IsDir:     e.IsDir,
			SizeBytes: e.SizeBytes,
		})
	}
	return protoMarshaler.Marshal(&pb.WorkbenchTree{
		Ref:     ref,
		Entries: pbEntries,
	})
}

func MarshalRESTFilePreview(p workbench.FilePreview) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.FilePreview{
		Path:      p.Path,
		Ref:       p.Ref,
		Content:   p.Content,
		SizeBytes: p.SizeBytes,
		Truncated: p.Truncated,
		IsBinary:  p.IsBinary,
		Language:  p.Language,
	})
}

func MarshalRESTCandidateDiff(candidateID, baseBranch, diffText string, files []workbench.FileChangeRef) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.CandidateDiffResponse{
		CandidateId: candidateID,
		BaseBranch:  baseBranch,
		Diff:        diffText,
		Files:       mapFileChangeSummaries(files),
	})
}

func uuidsToStrings(ids []uuid.UUID) []string {
	if len(ids) == 0 {
		return nil
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != uuid.Nil() {
			out = append(out, id.String())
		}
	}
	return out
}

func mapContextRecipeToProto(r cognition.ContextRecipe) *pb.ContextRecipe {
	var heads map[string]string
	if len(r.WorkbenchHeads) > 0 {
		heads = make(map[string]string, len(r.WorkbenchHeads))
		for k, v := range r.WorkbenchHeads {
			heads[k] = v
		}
	}

	var catID string
	if r.CatalystNodeID != uuid.Nil() {
		catID = r.CatalystNodeID.String()
	}

	return &pb.ContextRecipe{
		Id:               r.ID.String(),
		TargetNodeId:     r.TargetNodeID.String(),
		CatalystNodeId:   catID,
		SubGraphName:     r.SubGraphName,
		Role:             r.Role,
		Model:            r.Model,
		ThinkState:       r.ThinkState,
		ConfigScope:      mapConfigScopeToProto(r.ConfigScope),
		ConfigBlobSha:    r.ConfigBlobSHA,
		Iteration:        int32(r.Iteration),
		CreatedAt:        r.CreatedAt.UTC().Format(time.RFC3339),
		WorkbenchHeads:   heads,
		PrimaryFocus:     append([]string(nil), r.PrimaryFocus...),
		RelatedContext:   append([]string(nil), r.RelatedContext...),
		DormantLenses:    append([]string(nil), r.DormantLenses...),
		DroppedNodeIds:   uuidsToStrings(r.DroppedNodeIDs),
		DroppedFilePaths: append([]string(nil), r.DroppedFilePaths...),
		TokenSummary: &pb.RecipeTokenSummary{
			RulesTokens:      int32(r.TokenSummary.RulesTokens),
			MapbookTokens:    int32(r.TokenSummary.MapbookTokens),
			LongTermTokens:   int32(r.TokenSummary.LongTermTokens),
			WorkingMemTokens: int32(r.TokenSummary.WorkingMemTokens),
			CatalystTokens:   int32(r.TokenSummary.CatalystTokens),
			WorkbenchTokens:  int32(r.TokenSummary.WorkbenchTokens),
			TotalTokens:      int32(r.TokenSummary.TotalTokens),
		},
	}
}

func mapCompiledBundleToProto(b cognition.ThinkBundle) *pb.CompiledBundle {
	layerNames := make([]string, 0, len(b.Mapbook.Maps))
	for k := range b.Mapbook.Maps {
		layerNames = append(layerNames, k)
	}
	sort.Strings(layerNames)

	layers := make([]*pb.MapbookLayerEntry, 0, len(layerNames))
	for _, name := range layerNames {
		layers = append(layers, &pb.MapbookLayerEntry{
			Layer:   name,
			Content: b.Mapbook.Maps[name],
		})
	}

	working := make([]*pb.RecipeTrajectoryEvent, 0, len(b.Trajectory.WorkingMemory))
	for _, ev := range b.Trajectory.WorkingMemory {
		var idStr string
		if ev.ID != uuid.Nil() {
			idStr = ev.ID.String()
		}
		working = append(working, &pb.RecipeTrajectoryEvent{
			Id:      idStr,
			Role:    ev.Role,
			Content: ev.Content,
		})
	}

	var catID string
	if b.Trajectory.Catalyst.ID != uuid.Nil() {
		catID = b.Trajectory.Catalyst.ID.String()
	}

	wb := make([]*pb.WorkbenchItem, 0, len(b.Workbench))
	for _, item := range b.Workbench {
		tok := item.TokenCount
		if tok <= 0 && item.Content != "" {
			tok = cognition.EstimateTextTokens(item.Content)
		}
		wb = append(wb, &pb.WorkbenchItem{
			Path:       item.Path,
			Content:    item.Content,
			TokenCount: int32(tok),
		})
	}

	return &pb.CompiledBundle{
		Persona:               b.Rules.Persona,
		FormattingConstraints: b.Rules.FormattingConstraints,
		MapbookLayers:         layers,
		LongTermMemory:        append([]string(nil), b.Trajectory.LongTermMemory...),
		WorkingMemory:         working,
		Catalyst: &pb.RecipeTrajectoryEvent{
			Id:      catID,
			Role:    b.Trajectory.Catalyst.Role,
			Content: b.Trajectory.Catalyst.Content,
		},
		Workbench:  wb,
		ActiveTags: append([]string(nil), b.ActiveTags...),
	}
}

func mapContextDeltaToProto(d cognition.ContextDelta) *pb.ContextDelta {
	fileDeltas := make([]*pb.FileContextDelta, 0, len(d.FileDeltas))
	for _, fd := range d.FileDeltas {
		fileDeltas = append(fileDeltas, &pb.FileContextDelta{
			Path:      fd.Path,
			Status:    mapFileContextDeltaStatusToProto(fd.Status),
			OldTokens: int32(fd.OldTokens),
			NewTokens: int32(fd.NewTokens),
		})
	}
	return &pb.ContextDelta{
		Identical:             d.Identical,
		ConfigChanged:         d.ConfigChanged,
		OldConfigScope:        mapConfigScopeToProto(d.OldConfigScope),
		NewConfigScope:        mapConfigScopeToProto(d.NewConfigScope),
		PersonaChanged:        d.PersonaChanged,
		FormattingChanged:     d.FormattingChanged,
		ChangedMapbookLayers:  append([]string(nil), d.ChangedMapbookLayers...),
		AddedLongTermCount:    int32(d.AddedLongTermCount),
		RemovedLongTermCount:  int32(d.RemovedLongTermCount),
		WorkingMemoryOldCount: int32(d.WorkingMemoryOldCount),
		WorkingMemoryNewCount: int32(d.WorkingMemoryNewCount),
		WorkingMemoryChanged:  d.WorkingMemoryChanged,
		CatalystChanged:       d.CatalystChanged,
		FileDeltas:            fileDeltas,
		TokenDelta:            int32(d.TokenDelta),
	}
}

func MarshalRESTRecipeSent(recipe cognition.ContextRecipe, sent cognition.ThinkBundle) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.RecipeInspectionResponse{
		Mode:   pb.RecipeInspectionMode_RECIPE_INSPECTION_MODE_SENT,
		Recipe: mapContextRecipeToProto(recipe),
		AsSent: mapCompiledBundleToProto(sent),
	})
}

func MarshalRESTRecipeComparison(
	recipe cognition.ContextRecipe,
	sent cognition.ThinkBundle,
	now cognition.ThinkBundle,
	delta cognition.ContextDelta,
	currentScope string,
	currentSHA string,
) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.RecipeInspectionResponse{
		Mode:               pb.RecipeInspectionMode_RECIPE_INSPECTION_MODE_COMPARE,
		Recipe:             mapContextRecipeToProto(recipe),
		AsSent:             mapCompiledBundleToProto(sent),
		AsNow:              mapCompiledBundleToProto(now),
		CurrentConfigScope: mapConfigScopeToProto(currentScope),
		CurrentConfigSha:   currentSHA,
		Delta:              mapContextDeltaToProto(delta),
	})
}

func MarshalRESTContextRecipeList(recipes []cognition.ContextRecipe) ([]byte, error) {
	pbList := make([]*pb.ContextRecipe, 0, len(recipes))
	for _, rec := range recipes {
		pbList = append(pbList, mapContextRecipeToProto(rec))
	}
	return protoMarshaler.Marshal(&pb.ContextRecipeList{
		Recipes: pbList,
	})
}
