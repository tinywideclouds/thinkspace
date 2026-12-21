package facade

import (
	"maps"
	"slices"

	pb "github.com/tinywideclouds.com/thinkspace/api/plugin/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func MapTreeEntriesToProto(entries []workbench.TreeEntry) []*pb.TreeEntry {
	if len(entries) == 0 {
		return nil
	}
	out := make([]*pb.TreeEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, &pb.TreeEntry{
			Path:      e.Path,
			Name:      e.Name,
			IsDir:     e.IsDir,
			SizeBytes: e.SizeBytes,
		})
	}
	return out
}

func MapTreeEntriesFromProto(entries []*pb.TreeEntry) []workbench.TreeEntry {
	if len(entries) == 0 {
		return []workbench.TreeEntry{}
	}
	out := make([]workbench.TreeEntry, 0, len(entries))
	for _, e := range entries {
		if e == nil {
			continue
		}
		out = append(out, workbench.TreeEntry{
			Path:      e.Path,
			Name:      e.Name,
			IsDir:     e.IsDir,
			SizeBytes: e.SizeBytes,
		})
	}
	return out
}

func MapRepoMountToProto(m workbench.RepoMount) *pb.RepoMount {
	return &pb.RepoMount{
		Name:          m.Name,
		RepoUrl:       m.RepoURL,
		DefaultBranch: m.DefaultBranch,
		ThinkState:    m.ThinkState,
	}
}

func MapRepoMountFromProto(p *pb.RepoMount) workbench.RepoMount {
	if p == nil {
		return workbench.RepoMount{}
	}
	return workbench.RepoMount{
		Name:          p.Name,
		RepoURL:       p.RepoUrl,
		DefaultBranch: p.DefaultBranch,
		ThinkState:    p.ThinkState,
	}
}

func MapWorkbenchStatusToProto(st workbench.Status) *pb.WorkbenchStatus {
	proposals := make([]*pb.ProposalRecord, 0, len(st.Proposals))
	for _, p := range st.Proposals {
		proposals = append(proposals, &pb.ProposalRecord{
			CandidateId: p.CandidateID,
			Status:      p.Status,
			Message:     p.Message,
			CommitSha:   p.CommitSHA,
		})
	}

	var heads map[string]string
	if len(st.Heads) > 0 {
		heads = maps.Clone(st.Heads)
	}

	return &pb.WorkbenchStatus{
		BaseBranch:         st.BaseBranch,
		CurrentRef:         st.CurrentRef,
		IsPreview:          st.IsPreview,
		PreviewCandidateId: st.PreviewCandidateID,
		Branches:           slices.Clone(st.Branches),
		ActiveCandidates:   slices.Clone(st.ActiveCandidates),
		Proposals:          proposals,
		Heads:              heads,
	}
}

func MapWorkbenchStatusFromProto(pbSt *pb.WorkbenchStatus) workbench.Status {
	if pbSt == nil {
		return workbench.Status{
			BaseBranch:       workbench.DefaultBaseBranch,
			CurrentRef:       workbench.DefaultBaseBranch,
			Branches:         []string{},
			ActiveCandidates: []string{},
			Proposals:        []workbench.ProposalRecord{},
		}
	}

	proposals := make([]workbench.ProposalRecord, 0, len(pbSt.Proposals))
	for _, p := range pbSt.Proposals {
		if p == nil {
			continue
		}
		proposals = append(proposals, workbench.ProposalRecord{
			CandidateID: p.CandidateId,
			Status:      p.Status,
			Message:     p.Message,
			CommitSHA:   p.CommitSha,
		})
	}

	branches := slices.Clone(pbSt.Branches)
	if branches == nil {
		branches = []string{}
	}
	active := slices.Clone(pbSt.ActiveCandidates)
	if active == nil {
		active = []string{}
	}

	var heads map[string]string
	if len(pbSt.Heads) > 0 {
		heads = maps.Clone(pbSt.Heads)
	}

	return workbench.Status{
		BaseBranch:         pbSt.BaseBranch,
		CurrentRef:         pbSt.CurrentRef,
		IsPreview:          pbSt.IsPreview,
		PreviewCandidateID: pbSt.PreviewCandidateId,
		Branches:           branches,
		ActiveCandidates:   active,
		Proposals:          proposals,
		Heads:              heads,
	}
}
