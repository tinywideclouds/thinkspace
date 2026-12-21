package thinkspace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SlugifySpaceID converts a human-readable ThinkSpace name or ID into a clean directory slug.
func SlugifySpaceID(raw string) string {
	slug := SlugifyChatID(raw)
	if slug == "" || slug == "configs" {
		return ""
	}
	return slug
}

// CreateSpace materializes a new ThinkSpace directory on disk (<baseRoot>/<spaceID>/workbench/main
// and <baseRoot>/<spaceID>/chats/configs), optionally recording display Name and initial ThinkState
// in space.json and running the registered ConfigScaffolder.
func (sm *ServiceManager) CreateSpace(_ context.Context, opts CreateSpaceOptions) (spaceID string, displayName string, err error) {
	if sm == nil {
		return "", "", fmt.Errorf("service manager is nil")
	}

	rawID := strings.TrimSpace(opts.ID)
	rawName := strings.TrimSpace(opts.Name)
	if rawID == "" {
		rawID = SlugifySpaceID(rawName)
	} else {
		rawID = SlugifySpaceID(rawID)
	}
	if rawID == "" {
		return "", "", fmt.Errorf("a valid ThinkSpace name or identifier is required")
	}
	if err := validateID(rawID); err != nil {
		return "", "", err
	}
	if rawID == ConfigsLocation || strings.HasPrefix(rawID, ".") {
		return "", "", fmt.Errorf("reserved space identifier %q", rawID)
	}

	if rawName == "" {
		rawName = rawID
	}

	spaceDir := filepath.Join(sm.baseRoot, rawID)
	if _, statErr := os.Stat(spaceDir); statErr == nil {
		return "", "", fmt.Errorf("thinkspace %q already exists", rawID)
	}

	mainRootDir := sm.SourceRootDirectory(rawID, DefaultSourceRootID)
	if err := os.MkdirAll(mainRootDir, 0755); err != nil {
		return "", "", fmt.Errorf("creating default workbench main root: %w", err)
	}

	configsDir := sm.SpaceConfigsDirectory(rawID)
	if err := os.MkdirAll(configsDir, 0755); err != nil {
		return "", "", fmt.Errorf("creating space configs directory: %w", err)
	}

	sm.mu.RLock()
	scaffolder := sm.configScaffolder
	sm.mu.RUnlock()
	if scaffolder != nil {
		scaffolder(configsDir)
	}

	initialTS := strings.TrimSpace(opts.ThinkState)
	if err := sm.UpdateSpaceState(rawID, func(st *SpaceState) {
		st.Name = rawName
		if initialTS != "" {
			st.ThinkState = initialTS
			st.AddThinkStateToRoot(DefaultSourceRootID, initialTS)
		} else if len(st.Roots) == 0 {
			st.UpsertRoot(SourceRoot{ID: DefaultSourceRootID, Name: "Main"})
		}
	}); err != nil {
		return "", "", err
	}

	if initialTS != "" && initialTS != "intake" {
		_, _, _ = sm.EnsureThinkStateConfig(rawID, initialTS)
	}

	return rawID, rawName, nil
}
