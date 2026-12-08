package candidate

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

const finalizeCleanupTimeout = 15 * time.Second

type trackedCandidate struct {
	cand     flows.Candidate
	resolved bool
}

// NormalizeID strips Git ref/branch/tag prefixes ("refs/heads/", "candidate/", "proposal-")
// to return the bare canonical candidate ID.
func NormalizeID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimPrefix(trimmed, "refs/heads/")
	trimmed = strings.TrimPrefix(trimmed, "refs/tags/")
	trimmed = strings.TrimPrefix(trimmed, "candidate/")
	trimmed = strings.TrimPrefix(trimmed, "proposal-")
	return strings.TrimSpace(trimmed)
}

func normalizeCandidateID(raw string) string {
	return NormalizeID(raw)
}

// LeanAgentRecords strips heavy transient payloads (StateDelta and RawPayload) before persisting
// AgentRecord manifests onto graph nodes or ledger mutations while retaining VCS pointer metadata.
func LeanAgentRecords(records []flows.AgentRecord) []flows.AgentRecord {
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

// CandidateTracker is a thread-safe VCS branch lifecycle owner for a flow execution.
// It tracks all candidate branches produced across stages and guarantees every unresolved
// candidate branch is rejected against its scoped baseBranch on Finalize.
type CandidateTracker struct {
	mu          sync.Mutex
	service     *thinkspace.Service
	chatAddress *thinkgraph.ChatAddress
	baseBranch  string

	order      []string
	candidates map[string]*trackedCandidate
}

func NewCandidateTracker(service *thinkspace.Service, chatAddress *thinkgraph.ChatAddress) *CandidateTracker {
	return NewCandidateTrackerOnBranch(service, chatAddress, "")
}

func NewCandidateTrackerOnBranch(service *thinkspace.Service, chatAddress *thinkgraph.ChatAddress, baseBranch string) *CandidateTracker {
	return &CandidateTracker{
		service:     service,
		chatAddress: chatAddress,
		baseBranch:  strings.TrimSpace(baseBranch),
		candidates:  make(map[string]*trackedCandidate),
	}
}

func (t *CandidateTracker) BaseBranch() string {
	t.mu.Lock()
	branch := t.baseBranch
	svc := t.service
	t.mu.Unlock()

	if branch != "" {
		return branch
	}
	if svc != nil {
		return svc.DefaultBranch()
	}
	return workbench.DefaultBaseBranch
}

func (t *CandidateTracker) SetBaseBranch(baseBranch string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.baseBranch = strings.TrimSpace(baseBranch)
}

func (t *CandidateTracker) RegisterCandidate(cand flows.Candidate) {
	id := NormalizeID(cand.ID)
	if id == "" {
		return
	}
	cand.ID = id

	t.mu.Lock()
	defer t.mu.Unlock()

	if existing, ok := t.candidates[id]; ok {
		existing.cand = cand
		return
	}
	t.order = append(t.order, id)
	t.candidates[id] = &trackedCandidate{cand: cand, resolved: false}
}

func (t *CandidateTracker) Candidates() []flows.Candidate {
	t.mu.Lock()
	defer t.mu.Unlock()

	result := make([]flows.Candidate, 0, len(t.order))
	for _, id := range t.order {
		if tc, ok := t.candidates[id]; ok {
			result = append(result, tc.cand)
		}
	}
	return result
}

func (t *CandidateTracker) FindCandidate(candidateID string) (flows.Candidate, bool) {
	id := NormalizeID(candidateID)
	if id == "" {
		return flows.Candidate{}, false
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	tc, ok := t.candidates[id]
	if !ok {
		return flows.Candidate{}, false
	}
	return tc.cand, true
}

func (t *CandidateTracker) ResolveCandidate(ctx context.Context, candidateID string, accept bool, reason string) error {
	id := NormalizeID(candidateID)
	if id == "" {
		return nil
	}

	var passed bool
	t.mu.Lock()
	if tc, ok := t.candidates[id]; ok {
		if tc.resolved {
			t.mu.Unlock()
			return nil
		}
		passed = tc.cand.Passed
		tc.resolved = true
	} else {
		t.order = append(t.order, id)
		t.candidates[id] = &trackedCandidate{
			cand:     flows.Candidate{ID: id},
			resolved: true,
		}
	}
	t.mu.Unlock()

	if t.service == nil {
		return nil
	}
	return t.service.ResolveCandidateOutcomeOnBranch(ctx, t.chatAddress, t.BaseBranch(), id, passed, accept, reason)
}

func (t *CandidateTracker) RetireMergedCandidate(
	ctx context.Context,
	candidateID string,
	reason string,
	files []workbench.FileChangeRef,
) error {
	id := NormalizeID(candidateID)
	if id == "" {
		return nil
	}

	var passed bool
	t.mu.Lock()
	if tc, ok := t.candidates[id]; ok {
		if tc.resolved {
			t.mu.Unlock()
			return nil
		}
		passed = tc.cand.Passed
		tc.resolved = true
	} else {
		t.order = append(t.order, id)
		t.candidates[id] = &trackedCandidate{
			cand:     flows.Candidate{ID: id},
			resolved: true,
		}
	}
	t.mu.Unlock()

	if t.service == nil {
		return nil
	}

	branch := t.BaseBranch()
	if len(files) == 0 {
		if rawDiff, diffErr := t.service.ReadCandidateOnBranch(ctx, t.chatAddress, branch, id); diffErr == nil && strings.TrimSpace(rawDiff) != "" {
			files = workbench.SummarizeUnifiedDiff(rawDiff)
		}
	}
	if err := t.service.CleanupCandidateOnBranch(ctx, t.chatAddress, branch, id, "Assembled into wave merge: "+reason); err != nil {
		return err
	}
	return t.service.AppendResolutionOutcomeWithFilesOnBranch(ctx, t.chatAddress, branch, id, passed, true, reason, files)
}

func (t *CandidateTracker) Finalize(ctx context.Context, fallbackReason string) error {
	t.mu.Lock()
	var unresolved []string
	for _, id := range t.order {
		if tc, ok := t.candidates[id]; ok && !tc.resolved {
			tc.resolved = true
			unresolved = append(unresolved, id)
		}
	}
	t.mu.Unlock()

	if t.service == nil || len(unresolved) == 0 {
		return nil
	}

	if ctx == nil {
		ctx = context.Background()
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finalizeCleanupTimeout)
	defer cancel()

	reason := strings.TrimSpace(fallbackReason)
	if reason == "" {
		reason = "Flow finalized"
	}

	branch := t.BaseBranch()
	var errs []error
	for _, id := range unresolved {
		if err := t.service.CleanupCandidateOnBranch(cleanupCtx, t.chatAddress, branch, id, reason); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
