package turn

import (
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// resolveEffectiveRegistry overlays <spaceID>/chats/configs/ and optional <spaceID>/chats/<chatID>/configs/
// onto base so mid-chat YAML edits take effect immediately without restarting the process.
func resolveEffectiveRegistry(base *config.Registry, svc *thinkspace.Service, addr *thinkgraph.ChatAddress) *config.Registry {
	if base == nil || svc == nil || addr == nil {
		return base
	}
	resolved, err := base.ResolveForChat(svc.WorkspaceRoot(), addr.ProjectID, addr.ChatID)
	if err != nil || resolved == nil {
		return base
	}
	return resolved
}

// buildCandidateReviewOptions constructs a candidate review roster pairing each candidate branch
// with its agent label, verification status/trace, and lightweight changed-file pointers.
func buildCandidateReviewOptions(candidates []flows.Candidate, records []flows.AgentRecord) []CandidateReviewOption {
	if len(candidates) == 0 {
		return nil
	}
	recordByCand := make(map[string]flows.AgentRecord, len(records))
	recordByAgent := make(map[string]flows.AgentRecord, len(records))
	for _, r := range records {
		if r.CandidateID != "" {
			recordByCand[normalizeCandidateID(r.CandidateID)] = r
		}
		if r.AgentID != "" {
			recordByAgent[r.AgentID] = r
		}
	}

	opts := make([]CandidateReviewOption, 0, len(candidates))
	for _, c := range candidates {
		normID := normalizeCandidateID(c.ID)
		rec, hasRec := recordByCand[normID]
		if !hasRec && c.AgentID != "" {
			rec, hasRec = recordByAgent[c.AgentID]
		}

		agentID := c.AgentID
		if agentID == "" && hasRec {
			agentID = rec.AgentID
		}

		trace := strings.TrimSpace(c.Trace)
		if trace == "" && hasRec {
			trace = strings.TrimSpace(rec.VerificationTrace)
		}

		var filesCopy []workbench.FileChangeRef
		if hasRec && len(rec.Files) > 0 {
			filesCopy = append([]workbench.FileChangeRef(nil), rec.Files...)
		} else if len(c.Diff) > 0 {
			filesCopy = workbench.SummarizeUnifiedDiff(c.Diff)
		}

		opts = append(opts, CandidateReviewOption{
			CandidateID:       normID,
			BranchRef:         c.BranchRef(),
			AgentID:           agentID,
			Passed:            c.Passed,
			IsSynthesis:       strings.EqualFold(agentID, "synthesis") || strings.Contains(normID, "-synthesis"),
			VerificationTrace: trace,
			Files:             filesCopy,
		})
	}
	return opts
}

// leanAgentRecords strips heavy transient payloads (StateDelta and RawPayload) before persisting
// AgentRecord manifests onto graph nodes or ledger mutations while retaining VCS pointer metadata.
func leanAgentRecords(records []flows.AgentRecord) []flows.AgentRecord {
	if records == nil {
		return nil
	}
	lean := make([]flows.AgentRecord, len(records))
	for i, r := range records {
		var filesCopy []workbench.FileChangeRef
		if len(r.Files) > 0 {
			filesCopy = append([]workbench.FileChangeRef(nil), r.Files...)
		}
		lean[i] = flows.AgentRecord{
			AgentID:           r.AgentID,
			CandidateID:       r.CandidateID,
			Passed:            r.Passed,
			Instruction:       r.Instruction,
			VerificationTrace: r.VerificationTrace,
			BaseRef:           r.BaseRef,
			TargetRef:         r.TargetRef,
			Files:             filesCopy,
		}
	}
	return lean
}

// streamMultiplexer buffers generated text for internal subgraph turns while forwarding
// persisted graph nodes so subgraph views stay live without leaking raw patches into the chat stream.
type streamMultiplexer struct {
	buffer           strings.Builder
	sink             EventSink
	streamTextChunks bool
}

func (m *streamMultiplexer) OnTextChunk(chunk thinkspace.NodeChunk) {
	m.buffer.WriteString(chunk.Text)
	if m.streamTextChunks && m.sink != nil {
		m.sink.OnTextChunk(chunk)
	}
}

func (m *streamMultiplexer) StreamGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node) {
	if m.sink != nil {
		m.sink.StreamGraphEvent(address, node)
	}
}

func (m *streamMultiplexer) GetChunkChannel() chan<- thinkspace.NodeChunk {
	if m.sink != nil {
		return m.sink.GetChunkChannel()
	}
	return nil
}
