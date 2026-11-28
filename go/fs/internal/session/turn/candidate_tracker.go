package turn

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type trackedCandidate struct {
	cand     flows.Candidate
	resolved bool
}

// CandidateTracker is a thread-safe VCS branch lifecycle owner for a flow execution.
// It tracks all candidate branches produced across stages and guarantees every unresolved
// candidate branch is rejected on Finalize.
type CandidateTracker struct {
	mu          sync.Mutex
	service     *thinkspace.Service
	chatAddress *thinkgraph.ChatAddress

	order      []string
	candidates map[string]*trackedCandidate
}

func NewCandidateTracker(service *thinkspace.Service, chatAddress *thinkgraph.ChatAddress) *CandidateTracker {
	return &CandidateTracker{
		service:     service,
		chatAddress: chatAddress,
		candidates:  make(map[string]*trackedCandidate),
	}
}

func normalizeCandidateID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimPrefix(trimmed, "refs/heads/")
	trimmed = strings.TrimPrefix(trimmed, "refs/tags/")
	trimmed = strings.TrimPrefix(trimmed, "candidate/")
	trimmed = strings.TrimPrefix(trimmed, "proposal-")
	return strings.TrimSpace(trimmed)
}

func (t *CandidateTracker) RegisterCandidate(cand flows.Candidate) {
	id := normalizeCandidateID(cand.ID)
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
	id := normalizeCandidateID(candidateID)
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
	id := normalizeCandidateID(candidateID)
	if id == "" {
		return nil
	}

	t.mu.Lock()
	if tc, ok := t.candidates[id]; ok {
		if tc.resolved {
			t.mu.Unlock()
			return nil
		}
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
	return t.service.ResolveCandidate(ctx, t.chatAddress, id, accept, reason)
}

// RetireMergedCandidate marks a constituent worker candidate as resolved after its files have
// been assembled into a unified wave branch, archiving its proposal-<id> tag and appending an
// accepted CandidateResolution ledger record without clobbering the combined branch HEAD.
func (t *CandidateTracker) RetireMergedCandidate(
	ctx context.Context,
	candidateID string,
	reason string,
	files []workbench.FileChangeRef,
) error {
	id := normalizeCandidateID(candidateID)
	if id == "" {
		return nil
	}

	t.mu.Lock()
	if tc, ok := t.candidates[id]; ok {
		if tc.resolved {
			t.mu.Unlock()
			return nil
		}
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

	if len(files) == 0 {
		if rawDiff, diffErr := t.service.ReadCandidate(ctx, t.chatAddress, id); diffErr == nil && strings.TrimSpace(rawDiff) != "" {
			files = workbench.SummarizeUnifiedDiff(rawDiff)
		}
	}
	if err := t.service.CleanupCandidate(ctx, t.chatAddress, id, "Assembled into wave merge: "+reason); err != nil {
		return err
	}
	return t.service.AppendResolutionWithFiles(ctx, t.chatAddress, id, true, reason, files)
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

	reason := strings.TrimSpace(fallbackReason)
	if reason == "" {
		reason = "Flow finalized"
	}

	var errs []error
	for _, id := range unresolved {
		if err := t.service.CleanupCandidate(ctx, t.chatAddress, id, reason); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
