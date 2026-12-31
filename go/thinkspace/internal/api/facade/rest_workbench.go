package facade

import (
	"strings"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/fileindex/pkg/fileindex"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type UpdateSourceRootInput struct {
	Name               *string
	Runtime            thinkstate.Runtime
	DefaultBranch      *string
	ThinkStates        []string
	ReplaceThinkStates bool
}

func mapSourceRootToProto(r thinkspace.SourceRoot) *pb.SourceRoot {
	clean := r.Clone()
	return &pb.SourceRoot{
		Id:            clean.ID,
		Name:          clean.DisplayName(),
		Runtime:       mapRuntimeKindToProto(string(clean.Runtime)),
		RepoUrl:       clean.RepoURL,
		DefaultBranch: clean.DefaultBranch,
		ThinkStates:   append([]string(nil), clean.ThinkStates...),
	}
}

func mapSourceRootFromProto(m *pb.SourceRoot) thinkspace.SourceRoot {
	if m == nil {
		return thinkspace.SourceRoot{ID: thinkspace.DefaultSourceRootID}
	}
	return thinkspace.SourceRoot{
		ID:            m.Id,
		Name:          m.Name,
		Runtime:       mapRuntimeKindFromProto(m.Runtime),
		RepoURL:       m.RepoUrl,
		DefaultBranch: m.DefaultBranch,
		ThinkStates:   append([]string(nil), m.ThinkStates...),
	}.Clone()
}

func MarshalRESTSourceRoot(r thinkspace.SourceRoot) ([]byte, error) {
	return protoMarshaler.Marshal(mapSourceRootToProto(r))
}

func UnmarshalRESTSourceRoot(data []byte) (thinkspace.SourceRoot, error) {
	var msg pb.SourceRoot
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return thinkspace.SourceRoot{}, err
	}
	return mapSourceRootFromProto(&msg), nil
}

func MarshalRESTSourceRootList(roots []thinkspace.SourceRoot) ([]byte, error) {
	pbRoots := make([]*pb.SourceRoot, 0, len(roots))
	for _, r := range roots {
		pbRoots = append(pbRoots, mapSourceRootToProto(r))
	}
	return protoMarshaler.Marshal(&pb.SourceRootList{Roots: pbRoots})
}

func UnmarshalRESTSourceRootList(data []byte) ([]thinkspace.SourceRoot, error) {
	var msg pb.SourceRootList
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return nil, err
	}
	out := make([]thinkspace.SourceRoot, 0, len(msg.Roots))
	for _, r := range msg.Roots {
		out = append(out, mapSourceRootFromProto(r))
	}
	return out, nil
}

func MarshalRESTUpdateSourceRootRequest(in UpdateSourceRootInput) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.UpdateSourceRootRequest{
		Name:               in.Name,
		Runtime:            mapRuntimeKindToProto(string(in.Runtime)),
		DefaultBranch:      in.DefaultBranch,
		ThinkStates:        append([]string(nil), in.ThinkStates...),
		ReplaceThinkStates: in.ReplaceThinkStates,
	})
}

func UnmarshalRESTUpdateSourceRootRequest(data []byte) (UpdateSourceRootInput, error) {
	var msg pb.UpdateSourceRootRequest
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return UpdateSourceRootInput{}, err
	}
	return UpdateSourceRootInput{
		Name:               msg.Name,
		Runtime:            mapRuntimeKindFromProto(msg.Runtime),
		DefaultBranch:      msg.DefaultBranch,
		ThinkStates:        append([]string(nil), msg.ThinkStates...),
		ReplaceThinkStates: msg.ReplaceThinkStates,
	}, nil
}

// Deprecated: RepoMount codecs are retained for backwards compatibility with /api/spaces/{space_id}/repos.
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

func MarshalRESTWorkbenchStatus(st workbench.Status) ([]byte, error) {
	return MarshalRESTWorkbenchStatusForRoot(thinkspace.DefaultSourceRootID, st)
}

func MarshalRESTWorkbenchStatusForRoot(rootID string, st workbench.Status) ([]byte, error) {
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
		SourceRoot:         thinkspace.NormalizeSourceRootID(rootID),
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
	return MarshalRESTWorkbenchTreeForRoot(thinkspace.DefaultSourceRootID, ref, entries)
}

func MarshalRESTWorkbenchTreeForRoot(rootID string, ref string, entries []workbench.TreeEntry) ([]byte, error) {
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
		SourceRoot: thinkspace.NormalizeSourceRootID(rootID),
		Ref:        ref,
		Entries:    pbEntries,
	})
}

func MarshalRESTFilePreview(p workbench.FilePreview) ([]byte, error) {
	return MarshalRESTFilePreviewForRoot(thinkspace.DefaultSourceRootID, p)
}

func MarshalRESTFilePreviewForRoot(rootID string, p workbench.FilePreview) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.FilePreview{
		SourceRoot: thinkspace.NormalizeSourceRootID(rootID),
		Path:       p.Path,
		Ref:        p.Ref,
		Content:    p.Content,
		SizeBytes:  p.SizeBytes,
		Truncated:  p.Truncated,
		IsBinary:   p.IsBinary,
		Language:   p.Language,
	})
}

func MarshalRESTCandidateDiff(candidateID, baseBranch, diffText string, files []workbench.FileChangeRef) ([]byte, error) {
	return MarshalRESTCandidateDiffForRoot(thinkspace.DefaultSourceRootID, candidateID, baseBranch, diffText, files)
}

func MarshalRESTCandidateDiffForRoot(rootID, candidateID, baseBranch, diffText string, files []workbench.FileChangeRef) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.CandidateDiffResponse{
		SourceRoot:  thinkspace.NormalizeSourceRootID(rootID),
		CandidateId: candidateID,
		BaseBranch:  baseBranch,
		Diff:        diffText,
		Files:       mapFileChangeSummaries(files),
	})
}

type PipeWorkbenchInput struct {
	URI          string
	Command      string
	SourceRoot   string
	Path         string
	ChatID       string
	RecordTurn   *bool
	RetryEventID string
}

type PipeWorkbenchOutput struct {
	SpaceID       string
	SourceRoot    string
	Path          string
	FSURI         string
	SourceURI     string
	SourceURL     string
	Title         string
	RevisionID    string
	AccessedAt    string
	ContentSHA256 string
	CommitSHA     string
	TokenCount    int
	Truncated     bool
	OutboundLinks int
	RelatedLocal  []fileindex.RelatedFile
	PromptEventID string
	TurnEventID   string
}

func MarshalRESTPipeWorkbenchRequest(in PipeWorkbenchInput) ([]byte, error) {
	return protoMarshaler.Marshal(&pb.PipeWorkbenchRequest{
		Uri:          strings.TrimSpace(in.URI),
		Command:      strings.TrimSpace(in.Command),
		SourceRoot:   strings.TrimSpace(in.SourceRoot),
		Path:         strings.TrimSpace(in.Path),
		ChatId:       strings.TrimSpace(in.ChatID),
		RecordTurn:   in.RecordTurn,
		RetryEventId: strings.TrimSpace(in.RetryEventID),
	})
}

func UnmarshalRESTPipeWorkbenchRequest(data []byte) (PipeWorkbenchInput, error) {
	var msg pb.PipeWorkbenchRequest
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return PipeWorkbenchInput{}, err
	}
	return PipeWorkbenchInput{
		URI:          strings.TrimSpace(msg.Uri),
		Command:      strings.TrimSpace(msg.Command),
		SourceRoot:   strings.TrimSpace(msg.SourceRoot),
		Path:         strings.TrimSpace(msg.Path),
		ChatID:       strings.TrimSpace(msg.ChatId),
		RecordTurn:   msg.RecordTurn,
		RetryEventID: strings.TrimSpace(msg.RetryEventId),
	}, nil
}

func MarshalRESTPipeWorkbenchResponse(out PipeWorkbenchOutput) ([]byte, error) {
	related := make([]*pb.RelatedWorkbenchFile, 0, len(out.RelatedLocal))
	for _, r := range out.RelatedLocal {
		related = append(related, &pb.RelatedWorkbenchFile{
			Path:     r.Path,
			Title:    r.Title,
			Tokens:   int32(r.Tokens),
			Relation: string(r.Relation),
			Headings: append([]string(nil), r.Headings...),
		})
	}
	return protoMarshaler.Marshal(&pb.PipeWorkbenchResponse{
		SpaceId:       out.SpaceID,
		SourceRoot:    out.SourceRoot,
		Path:          out.Path,
		FsUri:         out.FSURI,
		SourceUri:     out.SourceURI,
		SourceUrl:     out.SourceURL,
		Title:         out.Title,
		RevisionId:    out.RevisionID,
		AccessedAt:    out.AccessedAt,
		ContentSha256: out.ContentSHA256,
		CommitSha:     out.CommitSHA,
		TokenCount:    int32(out.TokenCount),
		Truncated:     out.Truncated,
		OutboundLinks: int32(out.OutboundLinks),
		RelatedLocal:  related,
		PromptEventId: out.PromptEventID,
		TurnEventId:   out.TurnEventID,
	})
}

func UnmarshalRESTPipeWorkbenchResponse(data []byte) (PipeWorkbenchOutput, error) {
	var msg pb.PipeWorkbenchResponse
	if err := protoUnmarshaler.Unmarshal(data, &msg); err != nil {
		return PipeWorkbenchOutput{}, err
	}
	related := make([]fileindex.RelatedFile, 0, len(msg.RelatedLocal))
	for _, r := range msg.RelatedLocal {
		if r == nil {
			continue
		}
		related = append(related, fileindex.RelatedFile{
			Path:     r.Path,
			Title:    r.Title,
			Tokens:   int(r.Tokens),
			Relation: fileindex.RelationKind(r.Relation),
			Headings: append([]string(nil), r.Headings...),
		})
	}
	return PipeWorkbenchOutput{
		SpaceID:       msg.SpaceId,
		SourceRoot:    msg.SourceRoot,
		Path:          msg.Path,
		FSURI:         msg.FsUri,
		SourceURI:     msg.SourceUri,
		SourceURL:     msg.SourceUrl,
		Title:         msg.Title,
		RevisionID:    msg.RevisionId,
		AccessedAt:    msg.AccessedAt,
		ContentSHA256: msg.ContentSha256,
		CommitSHA:     msg.CommitSha,
		TokenCount:    int(msg.TokenCount),
		Truncated:     msg.Truncated,
		OutboundLinks: int(msg.OutboundLinks),
		RelatedLocal:  related,
		PromptEventID: msg.PromptEventId,
		TurnEventID:   msg.TurnEventId,
	}, nil
}