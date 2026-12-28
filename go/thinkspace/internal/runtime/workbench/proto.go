package workbench

import (
	"maps"
	"slices"

	pb "github.com/tinywideclouds.com/thinkspace/api/plugin/v1"
	domainwb "github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func mapTreeEntriesToProto(entries []domainwb.TreeEntry) []*pb.TreeEntry {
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

func mapTreeEntriesFromProto(entries []*pb.TreeEntry) []domainwb.TreeEntry {
	if len(entries) == 0 {
		return []domainwb.TreeEntry{}
	}
	out := make([]domainwb.TreeEntry, 0, len(entries))
	for _, e := range entries {
		if e == nil {
			continue
		}
		out = append(out, domainwb.TreeEntry{
			Path:      e.Path,
			Name:      e.Name,
			IsDir:     e.IsDir,
			SizeBytes: e.SizeBytes,
		})
	}
	return out
}

func mapRepoMountToProto(m domainwb.RepoMount) *pb.RepoMount {
	return &pb.RepoMount{
		Name:          m.Name,
		RepoUrl:       m.RepoURL,
		DefaultBranch: m.DefaultBranch,
		ThinkState:    m.ThinkState,
	}
}

func mapRepoMountFromProto(p *pb.RepoMount) domainwb.RepoMount {
	if p == nil {
		return domainwb.RepoMount{}
	}
	return domainwb.RepoMount{
		Name:          p.Name,
		RepoURL:       p.RepoUrl,
		DefaultBranch: p.DefaultBranch,
		ThinkState:    p.ThinkState,
	}
}

func mapWorkbenchStatusToProto(st domainwb.Status) *pb.WorkbenchStatus {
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

func mapWorkbenchStatusFromProto(pbSt *pb.WorkbenchStatus) domainwb.Status {
	if pbSt == nil {
		return domainwb.Status{
			BaseBranch:       domainwb.DefaultBaseBranch,
			CurrentRef:       domainwb.DefaultBaseBranch,
			Branches:         []string{},
			ActiveCandidates: []string{},
			Proposals:        []domainwb.ProposalRecord{},
		}
	}

	proposals := make([]domainwb.ProposalRecord, 0, len(pbSt.Proposals))
	for _, p := range pbSt.Proposals {
		if p == nil {
			continue
		}
		proposals = append(proposals, domainwb.ProposalRecord{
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

	return domainwb.Status{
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