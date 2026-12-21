package candidate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// CandidateFileConflict describes a file path modified incompatibly by two or more candidates.
type CandidateFileConflict struct {
	Path         string   `json:"path"`
	CandidateIDs []string `json:"candidate_ids"`
}

func (c CandidateFileConflict) String() string {
	return fmt.Sprintf("%s (touched by %s)", c.Path, strings.Join(c.CandidateIDs, ", "))
}

// CandidateCollisionError is returned when attempting a mechanical merge across candidates with conflicting file edits.
type CandidateCollisionError struct {
	Conflicts []CandidateFileConflict
}

func (e *CandidateCollisionError) Error() string {
	if e == nil || len(e.Conflicts) == 0 {
		return "candidate file conflict"
	}
	parts := make([]string, 0, len(e.Conflicts))
	for _, c := range e.Conflicts {
		parts = append(parts, c.String())
	}
	return fmt.Sprintf("cannot mechanically merge overlapping candidate changes: %s", strings.Join(parts, "; "))
}

func extractCandidateTouchedPaths(cand flows.Candidate, rec *flows.AgentRecord) []string {
	seen := make(map[string]bool)
	var paths []string
	add := func(raw string) {
		clean, err := workbench.SanitizeRelativePath(strings.TrimSpace(raw))
		if err != nil || clean == "" || seen[clean] {
			return
		}
		seen[clean] = true
		paths = append(paths, clean)
	}

	for p := range cand.Files {
		add(p)
	}
	if rec != nil {
		for _, f := range rec.Files {
			add(f.Path)
			if f.OldPath != "" {
				add(f.OldPath)
			}
		}
	}
	if len(paths) == 0 && strings.TrimSpace(cand.Diff) != "" {
		for _, f := range workbench.SummarizeUnifiedDiff(cand.Diff) {
			add(f.Path)
			if f.OldPath != "" {
				add(f.OldPath)
			}
		}
	}
	slices.Sort(paths)
	return paths
}

// DetectCandidateFileConflicts inspects selectedIDs (or all candidates if selectedIDs is empty)
// and returns any file paths touched by 2+ candidates whose in-memory file contents are not byte-identical.
// It also returns hasKnownFiles=false if any inspected candidate has 0 known file paths.
func DetectCandidateFileConflicts(
	candidates []flows.Candidate,
	records []flows.AgentRecord,
	selectedIDs []string,
) (conflicts []CandidateFileConflict, inspectedCount int, allHaveKnownFiles bool) {
	recByCand := make(map[string]*flows.AgentRecord, len(records))
	recByAgent := make(map[string]*flows.AgentRecord, len(records))
	for i := range records {
		r := &records[i]
		if norm := NormalizeID(r.CandidateID); norm != "" {
			recByCand[norm] = r
		}
		if r.AgentID != "" {
			recByAgent[r.AgentID] = r
		}
	}

	filterSet := make(map[string]bool, len(selectedIDs))
	for _, id := range selectedIDs {
		if norm := NormalizeID(id); norm != "" {
			filterSet[norm] = true
		}
	}

	type touchEntry struct {
		candID     string
		hasContent bool
		content    string
	}
	touchesByPath := make(map[string][]touchEntry)
	allHaveKnownFiles = true

	for _, c := range candidates {
		normID := NormalizeID(c.ID)
		if normID == "" {
			continue
		}
		if len(filterSet) > 0 && !filterSet[normID] {
			continue
		}
		inspectedCount++

		rec := recByCand[normID]
		if rec == nil && c.AgentID != "" {
			rec = recByAgent[c.AgentID]
		}
		paths := extractCandidateTouchedPaths(c, rec)
		if len(paths) == 0 {
			allHaveKnownFiles = false
			continue
		}

		normFiles := make(map[string]string, len(c.Files))
		for rawP, body := range c.Files {
			if cleanP, err := workbench.SanitizeRelativePath(rawP); err == nil && cleanP != "" {
				normFiles[cleanP] = body
			}
		}

		for _, p := range paths {
			body, hasBody := normFiles[p]
			touchesByPath[p] = append(touchesByPath[p], touchEntry{
				candID:     normID,
				hasContent: hasBody,
				content:    body,
			})
		}
	}

	var conflictPaths []string
	for p, entries := range touchesByPath {
		if len(entries) <= 1 {
			continue
		}
		identical := entries[0].hasContent
		for i := 1; i < len(entries); i++ {
			if !entries[i].hasContent || entries[i].content != entries[0].content {
				identical = false
				break
			}
		}
		if !identical {
			conflictPaths = append(conflictPaths, p)
		}
	}
	slices.Sort(conflictPaths)

	for _, p := range conflictPaths {
		entries := touchesByPath[p]
		ids := make([]string, 0, len(entries))
		for _, e := range entries {
			if !slices.Contains(ids, e.candID) {
				ids = append(ids, e.candID)
			}
		}
		conflicts = append(conflicts, CandidateFileConflict{
			Path:         p,
			CandidateIDs: ids,
		})
	}

	return conflicts, inspectedCount, allHaveKnownFiles
}

// CanMechanicallyMergeCandidates reports whether the candidate pool contains 2+ mergeable
// candidates (preferring passed candidates when >=2 passed, otherwise all candidates)
// whose touched file sets have zero conflicts.
func CanMechanicallyMergeCandidates(candidates []flows.Candidate, records []flows.AgentRecord) bool {
	if len(candidates) < 2 {
		return false
	}
	var passedIDs []string
	var allIDs []string
	for _, c := range candidates {
		norm := NormalizeID(c.ID)
		if norm == "" {
			continue
		}
		allIDs = append(allIDs, norm)
		if c.Passed {
			passedIDs = append(passedIDs, norm)
		}
	}
	targetIDs := allIDs
	if len(passedIDs) >= 2 {
		targetIDs = passedIDs
	}
	if len(targetIDs) < 2 {
		return false
	}
	conflicts, count, allKnown := DetectCandidateFileConflicts(candidates, records, targetIDs)
	return count >= 2 && allKnown && len(conflicts) == 0
}

type adoptFilesJSONEnvelope struct {
	Thought    string                         `json:"thought"`
	AdoptFiles []flows.CandidateFileSelection `json:"adopt_files"`
	Patches    []json.RawMessage              `json:"patches"`
}

// ParseAdoptFilesEnvelope inspects an LLM response payload for a structured "adopt_files"
// manifest, returning any candidate file selections and whether explicit "patches" were also supplied.
func ParseAdoptFilesEnvelope(rawPayload string) (selections []flows.CandidateFileSelection, hasPatches bool, ok bool) {
	trimmed := strings.TrimSpace(rawPayload)
	if trimmed == "" {
		return nil, false, false
	}
	if !strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "```") {
		return nil, false, false
	}

	cleaned := trimmed
	if healed, modified := llm.DefaultJSONHealer().Heal(trimmed); modified {
		cleaned = healed
	}

	var env adoptFilesJSONEnvelope
	if err := json.Unmarshal([]byte(cleaned), &env); err != nil {
		return nil, false, false
	}
	if len(env.AdoptFiles) == 0 {
		return nil, len(env.Patches) > 0, false
	}
	return env.AdoptFiles, len(env.Patches) > 0, true
}

func stripCandidatePrefixFromPath(rawPath string, candID string) string {
	trimmed := strings.TrimSpace(rawPath)
	for _, prefix := range []string{
		"candidate/" + candID + "/",
		"proposal-" + candID + "/",
		candID + "/",
	} {
		if strings.HasPrefix(trimmed, prefix) {
			return strings.TrimPrefix(trimmed, prefix)
		}
	}
	return trimmed
}

func resolveSourceCandidateFilesOnBranch(
	ctx context.Context,
	service *thinkspace.Service,
	chatSession *thinkgraph.ChatAddress,
	baseBranch string,
	candID string,
	inMemory map[string]string,
) (map[string]string, error) {
	files := make(map[string]string, len(inMemory))
	for rawPath, content := range inMemory {
		cleanPath, err := workbench.SanitizeRelativePath(rawPath)
		if err != nil {
			continue
		}
		files[cleanPath] = content
	}
	if len(files) > 0 {
		return files, nil
	}

	if service == nil || chatSession == nil {
		return files, nil
	}

	effectiveBase := strings.TrimSpace(baseBranch)
	if effectiveBase == "" {
		effectiveBase = service.DefaultBranch()
	}

	rawDiff, err := service.ReadCandidateOnBranch(ctx, chatSession, effectiveBase, candID)
	if err != nil {
		return nil, err
	}
	refs := workbench.SummarizeUnifiedDiff(rawDiff)
	if len(refs) == 0 {
		return files, nil
	}

	explorer := service.Explorer(chatSession.ProjectID)
	if explorer == nil {
		return files, nil
	}
	for _, ref := range refs {
		if ref.Status == "deleted" || ref.Path == "" {
			continue
		}
		preview, inspErr := explorer.InspectFile(ctx, effectiveBase, "candidate/"+candID, ref.Path)
		if inspErr == nil && !preview.IsBinary {
			files[ref.Path] = preview.Content
		}
	}
	return files, nil
}

// ApplyCandidateFileSelections copies files selected from source candidates directly into sandbox
// without regenerating source tokens. A path entry of "*" adopts all changed files from that candidate.
func ApplyCandidateFileSelections(
	ctx context.Context,
	sandbox workbench.FileWorkspace,
	service *thinkspace.Service,
	chatSession *thinkgraph.ChatAddress,
	candidates []flows.Candidate,
	selections []flows.CandidateFileSelection,
) ([]string, error) {
	return ApplyCandidateFileSelectionsOnBranch(ctx, sandbox, service, chatSession, "", candidates, selections)
}

func ApplyCandidateFileSelectionsOnBranch(
	ctx context.Context,
	sandbox workbench.FileWorkspace,
	service *thinkspace.Service,
	chatSession *thinkgraph.ChatAddress,
	baseBranch string,
	candidates []flows.Candidate,
	selections []flows.CandidateFileSelection,
) ([]string, error) {
	if sandbox == nil {
		return nil, fmt.Errorf("target sandbox is nil")
	}
	if len(selections) == 0 {
		return nil, nil
	}

	effectiveBase := strings.TrimSpace(baseBranch)
	if effectiveBase == "" && service != nil {
		effectiveBase = service.DefaultBranch()
	}

	candByID := make(map[string]flows.Candidate, len(candidates))
	availableIDs := make([]string, 0, len(candidates))
	for _, c := range candidates {
		norm := normalizeCandidateID(c.ID)
		if norm == "" {
			continue
		}
		candByID[norm] = c
		availableIDs = append(availableIDs, norm)
	}
	slices.Sort(availableIDs)

	var writtenPaths []string
	seenWritten := make(map[string]bool)

	for _, sel := range selections {
		candID := normalizeCandidateID(sel.CandidateID)
		if candID == "" {
			return nil, fmt.Errorf("adopt_files entry is missing candidate_id")
		}
		if len(sel.Paths) == 0 {
			return nil, fmt.Errorf("adopt_files entry for candidate %q must specify non-empty paths (or [\"*\"])", candID)
		}

		cand, inSlice := candByID[candID]
		candFiles, resolveErr := resolveSourceCandidateFilesOnBranch(ctx, service, chatSession, effectiveBase, candID, cand.Files)
		if !inSlice && (resolveErr != nil || len(candFiles) == 0) {
			return nil, fmt.Errorf("unknown source candidate %q (available: %s)", candID, strings.Join(availableIDs, ", "))
		}

		if slices.Contains(sel.Paths, "*") {
			if len(candFiles) == 0 {
				return nil, fmt.Errorf("source candidate %q has no changed files to adopt", candID)
			}
			sortedPaths := make([]string, 0, len(candFiles))
			for p := range candFiles {
				sortedPaths = append(sortedPaths, p)
			}
			slices.Sort(sortedPaths)

			for _, p := range sortedPaths {
				if err := sandbox.WriteFile(ctx, p, []byte(candFiles[p])); err != nil {
					return nil, fmt.Errorf("writing adopted file %s from %s: %w", p, candID, err)
				}
				if !seenWritten[p] {
					seenWritten[p] = true
					writtenPaths = append(writtenPaths, p)
				}
			}
			continue
		}

		for _, rawPath := range sel.Paths {
			stripped := stripCandidatePrefixFromPath(rawPath, candID)
			cleanPath, err := workbench.SanitizeRelativePath(stripped)
			if err != nil {
				return nil, fmt.Errorf("invalid adopted file path %q: %w", rawPath, err)
			}

			content, exists := candFiles[cleanPath]
			if !exists && service != nil && chatSession != nil {
				if explorer := service.Explorer(chatSession.ProjectID); explorer != nil {
					if preview, inspErr := explorer.InspectFile(ctx, effectiveBase, "candidate/"+candID, cleanPath); inspErr == nil && !preview.IsBinary {
						content = preview.Content
						exists = true
					}
				}
			}
			if !exists {
				return nil, fmt.Errorf("file %q not found in candidate %q", cleanPath, candID)
			}

			if err := sandbox.WriteFile(ctx, cleanPath, []byte(content)); err != nil {
				return nil, fmt.Errorf("writing adopted file %s from %s: %w", cleanPath, candID, err)
			}
			if !seenWritten[cleanPath] {
				seenWritten[cleanPath] = true
				writtenPaths = append(writtenPaths, cleanPath)
			}
		}
	}

	return writtenPaths, nil
}

// AssembleCandidatesIntoBranch spawns an integration CandidateSandbox off the default branch,
// applies zero-token file selections across one or more source candidates, optionally runs
// ThinkState verification on the combined tree, and delivers the assembled candidate branch.
func AssembleCandidatesIntoBranch(
	ctx context.Context,
	service *thinkspace.Service,
	chatSession *thinkgraph.ChatAddress,
	targetCandidateID string,
	agentID string,
	candidates []flows.Candidate,
	selections []flows.CandidateFileSelection,
	space thinkstate.ThinkState,
	commitMsg string,
) (flows.Candidate, flows.AgentRecord, error) {
	return AssembleCandidatesIntoBranchOnRef(
		ctx,
		service,
		chatSession,
		"",
		targetCandidateID,
		agentID,
		candidates,
		selections,
		space,
		commitMsg,
	)
}

// AssembleCandidatesIntoBranchOnRef spawns an integration CandidateSandbox off baseBranch
// (defaulting to service.DefaultBranch() when empty) so wave merges stay isolated on Epic staging branches.
func AssembleCandidatesIntoBranchOnRef(
	ctx context.Context,
	service *thinkspace.Service,
	chatSession *thinkgraph.ChatAddress,
	baseBranch string,
	targetCandidateID string,
	agentID string,
	candidates []flows.Candidate,
	selections []flows.CandidateFileSelection,
	space thinkstate.ThinkState,
	commitMsg string,
) (flows.Candidate, flows.AgentRecord, error) {
	if service == nil {
		return flows.Candidate{}, flows.AgentRecord{}, fmt.Errorf("workspace service is nil")
	}
	if chatSession == nil {
		return flows.Candidate{}, flows.AgentRecord{}, fmt.Errorf("chat session address is nil")
	}
	normTargetID := normalizeCandidateID(targetCandidateID)
	if normTargetID == "" {
		return flows.Candidate{}, flows.AgentRecord{}, fmt.Errorf("target candidate ID cannot be empty")
	}

	effectiveBase := strings.TrimSpace(baseBranch)
	if effectiveBase == "" {
		effectiveBase = service.DefaultBranch()
	}

	sandbox, err := service.SpawnSandboxOnBranch(ctx, chatSession.ChatID, effectiveBase, normTargetID)
	if err != nil {
		return flows.Candidate{}, flows.AgentRecord{}, fmt.Errorf("spawning integration sandbox %s on %s: %w", normTargetID, effectiveBase, err)
	}
	if sandbox == nil {
		return flows.Candidate{}, flows.AgentRecord{}, fmt.Errorf("integration sandbox %s is nil", normTargetID)
	}
	defer func() {
		tdCtx := ctx
		if tdCtx == nil || tdCtx.Err() != nil {
			var cancel context.CancelFunc
			tdCtx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
		}
		_ = sandbox.TearDown(tdCtx)
	}()

	writtenPaths, err := ApplyCandidateFileSelectionsOnBranch(ctx, sandbox, service, chatSession, effectiveBase, candidates, selections)
	if err != nil {
		return flows.Candidate{}, flows.AgentRecord{}, err
	}

	if strings.TrimSpace(commitMsg) == "" {
		commitMsg = fmt.Sprintf("chore(wave): assemble %d file(s)", len(writtenPaths))
	}
	if err := sandbox.ApplyDraft(ctx, commitMsg); err != nil {
		return flows.Candidate{}, flows.AgentRecord{}, fmt.Errorf("committing assembled candidate %s: %w", normTargetID, err)
	}

	passed := true
	verifyTrace := ""
	if space != nil && space.Verifier() != nil {
		if verifyErr := space.Verifier().Verify(ctx, sandbox); verifyErr != nil {
			if errors.Is(verifyErr, context.Canceled) || (ctx != nil && ctx.Err() != nil) {
				if ctx != nil && ctx.Err() != nil {
					return flows.Candidate{}, flows.AgentRecord{}, ctx.Err()
				}
				return flows.Candidate{}, flows.AgentRecord{}, verifyErr
			}
			passed = false
			verifyTrace = verifyErr.Error()
		}
	}

	if err := sandbox.DeliverForReview(ctx); err != nil {
		return flows.Candidate{}, flows.AgentRecord{}, fmt.Errorf("delivering assembled candidate %s: %w", normTargetID, err)
	}

	var diff string
	var fileRefs []workbench.FileChangeRef
	if readDiff, diffErr := service.ReadCandidateOnBranch(ctx, chatSession, effectiveBase, normTargetID); diffErr == nil {
		diff = readDiff
		fileRefs = workbench.SummarizeUnifiedDiff(readDiff)
	}

	filesMap := make(map[string]string, len(writtenPaths))
	for _, p := range writtenPaths {
		raw, readErr := sandbox.ReadFile(ctx, p)
		if readErr != nil {
			return flows.Candidate{}, flows.AgentRecord{}, fmt.Errorf("reading assembled file %s from sandbox %s: %w", p, normTargetID, readErr)
		}
		filesMap[p] = string(raw)
	}

	if agentID == "" {
		agentID = "wave_assembler"
	}

	cand := flows.Candidate{
		ID:         normTargetID,
		AgentID:    agentID,
		Passed:     passed,
		Trace:      verifyTrace,
		Diff:       diff,
		Files:      filesMap,
		RawPayload: commitMsg,
	}

	rec := flows.AgentRecord{
		AgentID:           agentID,
		CandidateID:       normTargetID,
		Passed:            passed,
		Instruction:       commitMsg,
		VerificationTrace: verifyTrace,
		StateDelta:        diff,
		BaseRef:           effectiveBase,
		TargetRef:         "candidate/" + normTargetID,
		Files:             fileRefs,
	}

	return cand, rec, nil
}
