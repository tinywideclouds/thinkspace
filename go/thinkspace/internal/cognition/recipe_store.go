package cognition

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"uuid"
)

// FileRecipeStore persists ContextRecipes under <ledgerDir>/recipes/ and deduplicated
// content blobs under <ledgerDir>/blobs/.
type FileRecipeStore struct {
	ledgerDir string
}

func NewFileRecipeStore(ledgerDir string) *FileRecipeStore {
	return &FileRecipeStore{ledgerDir: ledgerDir}
}

func isValidHexSHA256(sha string) bool {
	if len(sha) != 64 {
		return false
	}
	for i := 0; i < len(sha); i++ {
		c := sha[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func (s *FileRecipeStore) PutBlob(content string) (string, error) {
	if content == "" {
		return "", nil
	}
	if s.ledgerDir == "" {
		return "", fmt.Errorf("ledger directory is empty")
	}

	sha := HashTextSHA256(content)
	blobsDir := filepath.Join(s.ledgerDir, "blobs")
	destPath := filepath.Join(blobsDir, sha)

	if _, err := os.Stat(destPath); err == nil {
		return sha, nil
	}

	if err := os.MkdirAll(blobsDir, 0755); err != nil {
		return "", fmt.Errorf("creating blobs directory: %w", err)
	}

	tmpFile, err := os.CreateTemp(blobsDir, ".blob-*")
	if err != nil {
		return "", fmt.Errorf("creating temp blob: %w", err)
	}
	tmpName := tmpFile.Name()

	if _, writeErr := tmpFile.WriteString(content); writeErr != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("writing temp blob: %w", writeErr)
	}
	if closeErr := tmpFile.Close(); closeErr != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("closing temp blob: %w", closeErr)
	}
	if renameErr := os.Rename(tmpName, destPath); renameErr != nil {
		_ = os.Remove(tmpName)
		if _, statErr := os.Stat(destPath); statErr == nil {
			return sha, nil
		}
		return "", fmt.Errorf("renaming temp blob: %w", renameErr)
	}
	return sha, nil
}

func (s *FileRecipeStore) GetBlob(sha string) (string, error) {
	if sha == "" {
		return "", nil
	}
	if !isValidHexSHA256(sha) {
		return "", fmt.Errorf("invalid sha256 blob key: %q", sha)
	}
	path := filepath.Join(s.ledgerDir, "blobs", sha)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("reading blob %s: %w", sha, err)
	}
	return string(data), nil
}

func (s *FileRecipeStore) SaveRecipe(recipe ContextRecipe) error {
	if s.ledgerDir == "" {
		return fmt.Errorf("ledger directory is empty")
	}
	if recipe.ID == uuid.Nil() {
		return fmt.Errorf("recipe ID cannot be nil")
	}

	recipesDir := filepath.Join(s.ledgerDir, "recipes")
	if err := os.MkdirAll(recipesDir, 0755); err != nil {
		return fmt.Errorf("creating recipes directory: %w", err)
	}

	data, err := json.MarshalIndent(recipe, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling context recipe: %w", err)
	}

	destPath := filepath.Join(recipesDir, recipe.ID.String()+".json")
	tmpFile, err := os.CreateTemp(recipesDir, ".recipe-*")
	if err != nil {
		return fmt.Errorf("creating temp recipe file: %w", err)
	}
	tmpName := tmpFile.Name()

	if _, writeErr := tmpFile.Write(data); writeErr != nil {
		closeErr := tmpFile.Close()
		_ = os.Remove(tmpName)
		return errors.Join(fmt.Errorf("writing temp recipe: %w", writeErr), closeErr)
	}
	if closeErr := tmpFile.Close(); closeErr != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("closing temp recipe: %w", closeErr)
	}
	if renameErr := os.Rename(tmpName, destPath); renameErr != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("renaming temp recipe: %w", renameErr)
	}
	return nil
}

func (s *FileRecipeStore) LoadRecipe(recipeID string) (ContextRecipe, error) {
	trimmed := strings.TrimSpace(recipeID)
	if trimmed == "" || filepath.Base(trimmed) != trimmed || strings.Contains(trimmed, "..") {
		return ContextRecipe{}, fmt.Errorf("invalid recipe ID: %q", recipeID)
	}
	if _, err := uuid.Parse(trimmed); err != nil {
		return ContextRecipe{}, fmt.Errorf("invalid recipe UUID %q: %w", recipeID, err)
	}

	path := filepath.Join(s.ledgerDir, "recipes", trimmed+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		return ContextRecipe{}, fmt.Errorf("reading context recipe %s: %w", trimmed, err)
	}

	var recipe ContextRecipe
	if err := json.Unmarshal(data, &recipe); err != nil {
		return ContextRecipe{}, fmt.Errorf("unmarshaling context recipe %s: %w", trimmed, err)
	}
	return recipe, nil
}

func (s *FileRecipeStore) ListRecipesForNode(targetNodeID uuid.UUID) ([]ContextRecipe, error) {
	if targetNodeID == uuid.Nil() {
		return nil, nil
	}
	recipesDir := filepath.Join(s.ledgerDir, "recipes")
	entries, err := os.ReadDir(recipesDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading recipes directory: %w", err)
	}

	var matched []ContextRecipe
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		rec, loadErr := s.LoadRecipe(id)
		if loadErr != nil {
			continue
		}
		if rec.TargetNodeID == targetNodeID {
			matched = append(matched, rec)
		}
	}

	sort.Slice(matched, func(i, j int) bool {
		if matched[i].Iteration != matched[j].Iteration {
			return matched[i].Iteration < matched[j].Iteration
		}
		return matched[i].ID.String() < matched[j].ID.String()
	})
	return matched, nil
}