package thinkspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// Deprecated: MigrateAlphaSpaceState upgrades pre-multi-root alpha space.json fields
// (top-level Runtime, SafeLocal, RepoURL, DefaultBranch, and Repos) into SpaceState.Roots
// and SpaceState.ThinkStates. Remove once alpha dev workspaces are migrated.
func MigrateAlphaSpaceState(state *SpaceState) bool {
	if state == nil {
		return false
	}

	migrated := false
	legacyRuntime := thinkstate.NormalizeRuntime(state.Runtime)
	legacyRepoURL := strings.TrimSpace(state.RepoURL)
	legacyBranch := strings.TrimSpace(state.DefaultBranch)
	primaryTS := strings.TrimSpace(state.ThinkState)

	if legacyRuntime != thinkstate.RuntimeUnspecified ||
		legacyRepoURL != "" ||
		legacyBranch != "" ||
		len(state.Repos) > 0 {

		// Ensure primary "main" root exists and absorbs any top-level single-repo fields.
		mainRoot := state.EffectiveRoot(DefaultSourceRootID)
		if mainRoot.Runtime == thinkstate.RuntimeUnspecified && legacyRuntime != thinkstate.RuntimeUnspecified {
			mainRoot.Runtime = legacyRuntime
		}
		if mainRoot.RepoURL == "" && legacyRepoURL != "" {
			mainRoot.RepoURL = legacyRepoURL
		}
		if mainRoot.DefaultBranch == "" && legacyBranch != "" {
			mainRoot.DefaultBranch = legacyBranch
		}
		if len(state.Repos) == 0 && primaryTS != "" && primaryTS != "intake" && len(mainRoot.ThinkStates) == 0 {
			mainRoot.ThinkStates = []string{primaryTS}
		}
		state.UpsertRoot(mainRoot)

		// Promote legacy RepoMount entries (<spaceID>/workbench/<Name>/) into peer SourceRoots.
		for _, repo := range state.Repos {
			name := strings.TrimSpace(repo.Name)
			if name == "" {
				continue
			}
			peer := state.EffectiveRoot(name)
			if peer.Name == "" {
				peer.Name = name
			}
			if peer.RepoURL == "" {
				peer.RepoURL = strings.TrimSpace(repo.RepoURL)
			}
			if peer.DefaultBranch == "" {
				peer.DefaultBranch = strings.TrimSpace(repo.DefaultBranch)
			}
			if peer.Runtime == thinkstate.RuntimeUnspecified && legacyRuntime != thinkstate.RuntimeUnspecified {
				peer.Runtime = legacyRuntime
			}
			if ts := strings.TrimSpace(repo.ThinkState); ts != "" {
				peer.ThinkStates = normalizeUniqueThinkStates(append(peer.ThinkStates, ts))
			}
			state.UpsertRoot(peer)
		}

		state.Runtime = ""
		state.RepoURL = ""
		state.DefaultBranch = ""
		state.Repos = nil
		migrated = true
	}

	if state.SafeLocal {
		targetTS := primaryTS
		if targetTS == "" || targetTS == "intake" {
			// Fall back to first non-intake ThinkState declared on any root if top-level ThinkState wasn't set.
			for _, r := range state.Roots {
				if len(r.ThinkStates) > 0 {
					targetTS = r.ThinkStates[0]
					break
				}
			}
		}
		if targetTS != "" && targetTS != "intake" {
			if _, alreadySet := state.ThinkStateSafeLocal(targetTS, false); !alreadySet || state.ThinkStates == nil || state.ThinkStates[targetTS].SafeLocal == nil {
				state.SetThinkStateSafeLocal(targetTS, true)
			}
			state.SafeLocal = false
			migrated = true
		}
	}

	// Normalize any already-populated Roots in place.
	for i := range state.Roots {
		state.Roots[i] = state.Roots[i].Clone()
	}

	return migrated
}

// Deprecated: MigrateAlphaWorkbenchDir moves legacy flat <spaceRoot>/workbench/* single-root
// contents (such as .git, src/, docs/) into <spaceRoot>/workbench/main/ whenever workbench/main
// does not yet exist, leaving any peer repository directories (<spaceRoot>/workbench/<peerRoot>/)
// untouched as siblings of main/. Remove once alpha dev workspaces are migrated.
func MigrateAlphaWorkbenchDir(spaceRoot string, state SpaceState) (bool, error) {
	if strings.TrimSpace(spaceRoot) == "" {
		return false, nil
	}

	wbDir := filepath.Join(spaceRoot, WorkbenchLocation)
	wbInfo, err := os.Stat(wbDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("stat workbench directory %s: %w", wbDir, err)
	}
	if !wbInfo.IsDir() {
		return false, nil
	}

	mainDir := filepath.Join(wbDir, DefaultSourceRootID)
	if _, statErr := os.Stat(mainDir); statErr == nil {
		return false, nil
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return false, fmt.Errorf("stat main root directory %s: %w", mainDir, statErr)
	}

	entries, err := os.ReadDir(wbDir)
	if err != nil {
		return false, fmt.Errorf("reading workbench directory %s: %w", wbDir, err)
	}
	if len(entries) == 0 {
		return false, nil
	}

	knownPeerRoots := make(map[string]bool)
	for _, r := range state.Roots {
		id := r.NormalizedID()
		if id != DefaultSourceRootID {
			knownPeerRoots[id] = true
		}
	}
	for _, repo := range state.Repos {
		if name := strings.TrimSpace(repo.Name); name != "" && name != DefaultSourceRootID {
			knownPeerRoots[name] = true
		}
	}

	_, hasTopLevelGitErr := os.Stat(filepath.Join(wbDir, ".git"))
	hasTopLevelGit := hasTopLevelGitErr == nil

	var toMove []string
	for _, entry := range entries {
		name := entry.Name()
		if knownPeerRoots[name] {
			continue
		}
		// If there is no top-level workbench/.git, any subdirectory carrying its own .git
		// is already an independent peer repository root.
		if !hasTopLevelGit && entry.IsDir() && !strings.HasPrefix(name, ".") {
			if _, subGitErr := os.Stat(filepath.Join(wbDir, name, ".git")); subGitErr == nil {
				continue
			}
		}
		toMove = append(toMove, name)
	}

	if len(toMove) == 0 {
		return false, nil
	}

	stageDir, err := os.MkdirTemp(spaceRoot, ".workbench-alpha-migrate-*")
	if err != nil {
		return false, fmt.Errorf("creating alpha migration staging directory: %w", err)
	}
	cleanupStage := func() {
		_ = os.RemoveAll(stageDir)
	}

	for _, name := range toMove {
		src := filepath.Join(wbDir, name)
		dst := filepath.Join(stageDir, name)
		if renameErr := os.Rename(src, dst); renameErr != nil {
			// Roll back any already-moved entries before returning the error.
			if movedEntries, rErr := os.ReadDir(stageDir); rErr == nil {
				for _, moved := range movedEntries {
					_ = os.Rename(filepath.Join(stageDir, moved.Name()), filepath.Join(wbDir, moved.Name()))
				}
			}
			cleanupStage()
			return false, fmt.Errorf("moving legacy workbench item %q into staging: %w", name, renameErr)
		}
	}

	if err := os.Rename(stageDir, mainDir); err != nil {
		if movedEntries, rErr := os.ReadDir(stageDir); rErr == nil {
			for _, moved := range movedEntries {
				_ = os.Rename(filepath.Join(stageDir, moved.Name()), filepath.Join(wbDir, moved.Name()))
			}
		}
		cleanupStage()
		return false, fmt.Errorf("finalizing migrated main workbench root %s: %w", mainDir, err)
	}

	return true, nil
}
