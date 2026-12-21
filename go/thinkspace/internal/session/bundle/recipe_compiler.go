package bundle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// RecipeComparison pairs an exact historical ThinkBundle (AsSent) with a live counterfactual
// re-evaluation (AsNow) and their structured ContextDelta.
type RecipeComparison struct {
	Recipe             cognition.ContextRecipe `json:"recipe"`
	AsSent             cognition.ThinkBundle   `json:"as_sent"`
	AsNow              cognition.ThinkBundle   `json:"as_now"`
	CurrentConfigScope string                  `json:"current_config_scope,omitempty"`
	CurrentConfigSHA   string                  `json:"current_config_sha,omitempty"`
	Delta              cognition.ContextDelta  `json:"delta"`
}

// RecipeCompiler reconstructs historical ThinkBundles from ContextRecipes (T_sent)
// and simulates what the same turn's context bundle would look like right now (T_now).
type RecipeCompiler struct {
	logger    *slog.Logger
	registry  *config.Registry
	service   *thinkspace.Service
	assembler *BundleAssembler
}

func NewRecipeCompiler(
	logger *slog.Logger,
	registry *config.Registry,
	service *thinkspace.Service,
	assembler *BundleAssembler,
) *RecipeCompiler {
	if assembler == nil && service != nil {
		assembler = NewBundleAssemblerWithWorkspaceFS(
			logger,
			service.Graph(),
			thinkgraph.NewContextProjecter(),
			registry,
			service.WorkspaceRoot(),
			service.WorkspaceFS,
		)
		assembler.SetActiveSourceRoot(service.SourceRoot())
		assembler.SetVirtualRegistry(service.VirtualRegistry())
	} else if assembler != nil && service != nil {
		assembler.SetActiveSourceRoot(service.SourceRoot())
		assembler.SetVirtualRegistry(service.VirtualRegistry())
	}
	return &RecipeCompiler{
		logger:    logger,
		registry:  registry,
		service:   service,
		assembler: assembler,
	}
}

func (c *RecipeCompiler) logWarn(ctx context.Context, msg string, args ...any) {
	if c != nil && c.logger != nil {
		c.logger.WarnContext(ctx, msg, args...)
	}
}

// CompileAsSent loads recipeID from the chat ledger and inflates the exact bit-for-bit ThinkBundle sent at T_sent.
func (c *RecipeCompiler) CompileAsSent(
	_ context.Context,
	chat *thinkgraph.ChatAddress,
	recipeID string,
) (cognition.ContextRecipe, cognition.ThinkBundle, error) {
	if c.service == nil || chat == nil {
		return cognition.ContextRecipe{}, cognition.ThinkBundle{}, fmt.Errorf("workspace service or chat address is nil")
	}
	store := c.service.RecipeStore(chat)
	if store == nil {
		return cognition.ContextRecipe{}, cognition.ThinkBundle{}, fmt.Errorf("recipe store unavailable for chat %s", chat.ChatID)
	}

	recipe, err := store.LoadRecipe(recipeID)
	if err != nil {
		return cognition.ContextRecipe{}, cognition.ThinkBundle{}, err
	}

	reconstructed, err := cognition.ReconstructBundleFromRecipe(store, recipe)
	if err != nil {
		return cognition.ContextRecipe{}, cognition.ThinkBundle{}, err
	}
	return recipe, reconstructed, nil
}

func (c *RecipeCompiler) resolveCurrentChatHorizonAndBranch(
	ctx context.Context,
	chat *thinkgraph.ChatAddress,
	recipe cognition.ContextRecipe,
) (uuid.UUID, string, thinkgraph.GraphID) {
	horizon := recipe.DigestionHorizon
	isAsideRecipe := thinkgraph.IsAsideSubGraph(recipe.SubGraphName)
	isEphemeralFlow := thinkgraph.IsFlowSubGraph(recipe.SubGraphName) || thinkgraph.IsEpicSubGraph(recipe.SubGraphName)

	branch := recipe.SubGraphName
	if branch == "" || isEphemeralFlow {
		branch = chat.SubGraph.Name
	}
	if branch == "" {
		branch = thinkgraph.MainSubGraphName
	}

	var graphID thinkgraph.GraphID
	if branch == chat.SubGraph.Name {
		graphID = chat.SubGraph.GraphID
	}

	metaPath := filepath.Join(c.service.WorkspaceRoot(), chat.ProjectID, "chats", chat.ChatID, "meta.json")
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			c.logWarn(ctx, "failed reading chat meta.json during recipe simulation", "path", metaPath, "error", err)
		}
		return horizon, branch, graphID
	}

	var meta thinkspace.ChatMeta
	if unmarshalErr := json.Unmarshal(raw, &meta); unmarshalErr != nil {
		c.logWarn(ctx, "failed unmarshaling chat meta.json during recipe simulation", "path", metaPath, "error", unmarshalErr)
		return horizon, branch, graphID
	}

	if meta.DigestionHorizon != uuid.Nil() {
		horizon = meta.DigestionHorizon
	}
	if !isAsideRecipe && !isEphemeralFlow && recipe.SubGraphName == "" && meta.ActiveBranch != "" {
		branch = meta.ActiveBranch
	}
	if rawGID, ok := meta.BranchGraphIDs[branch]; ok && rawGID != "" {
		parsedGID, parseErr := thinkgraph.ParseGraphID(rawGID)
		if parseErr != nil {
			c.logWarn(ctx, "failed parsing branch GraphID from chat meta.json", "branch", branch, "graph_id", rawGID, "error", parseErr)
		} else {
			graphID = parsedGID
		}
	}
	return horizon, branch, graphID
}

// SimulateAsNow re-evaluates the recipe's context assembly against the current chat graph,
// current digests/horizon, current 2-tier ThinkState YAML, and current HEAD workbench files.
func (c *RecipeCompiler) SimulateAsNow(
	ctx context.Context,
	chat *thinkgraph.ChatAddress,
	recipe cognition.ContextRecipe,
) (cognition.ThinkBundle, config.ConfigProvenance, error) {
	if c.service == nil || chat == nil {
		return cognition.ThinkBundle{}, config.ConfigProvenance{}, fmt.Errorf("workspace service or chat address is nil")
	}

	effectiveReg := ResolveEffectiveRegistry(c.registry, c.service, chat)
	if effectiveReg == nil {
		return cognition.ThinkBundle{}, config.ConfigProvenance{}, fmt.Errorf("configuration registry is nil")
	}

	thinkStateName := recipe.ThinkState
	if thinkStateName == "" {
		thinkStateName = "intake"
	}

	space, ok := effectiveReg.GetThinkState(thinkStateName)
	if !ok {
		return cognition.ThinkBundle{}, config.ConfigProvenance{}, fmt.Errorf("think state %q not found in current registry", thinkStateName)
	}
	prov, _ := effectiveReg.GetProvenance(thinkStateName)

	store := c.service.RecipeStore(chat)
	var asSent cognition.ThinkBundle
	if store != nil {
		reconstructed, recErr := cognition.ReconstructBundleFromRecipe(store, recipe)
		if recErr != nil {
			c.logWarn(ctx, "failed reconstructing T_sent bundle during SimulateAsNow", "recipe_id", recipe.ID, "error", recErr)
		} else {
			asSent = reconstructed
		}
	}

	isParentSummary := recipe.Role == "synthesis_review" || recipe.Role == "milestone_summary"
	isIsolatedRole := recipe.Role == "worker" ||
		recipe.Role == "synthesis" ||
		recipe.Role == "challenger" ||
		recipe.Role == "wave_reviewer" ||
		isParentSummary
	if isIsolatedRole {
		var liveItems []cognition.WorkbenchItem
		if len(recipe.WorkbenchFiles) > 0 {
			reader := c.service.WorkbenchReader(chat)
			for _, f := range recipe.WorkbenchFiles {
				data, readErr := reader.ReadFile(ctx, f.Path)
				if readErr != nil {
					if !errors.Is(readErr, os.ErrNotExist) {
						c.logWarn(ctx, "failed reading live workbench file during isolated recipe simulation", "path", f.Path, "error", readErr)
					}
					continue
				}
				content := string(data)
				liveItems = append(liveItems, cognition.WorkbenchItem{
					Path:       f.Path,
					Content:    content,
					TokenCount: cognition.EstimateTextTokens(content),
				})
			}
		}

		persona := space.Config().RoleSystemPrompt(recipe.Role)
		if isParentSummary {
			persona = space.Config().ManagerSystemPrompt()
		}

		var digest string
		if len(asSent.Trajectory.LongTermMemory) > 0 {
			digest = asSent.Trajectory.LongTermMemory[0]
		}

		nowBundle := c.assembler.AssembleWorkerBundle(
			ctx,
			chat.ProjectID,
			space,
			persona,
			digest,
			asSent.Trajectory.Catalyst.Content,
			liveItems,
		)
		switch {
		case isParentSummary || recipe.Role == "wave_reviewer":
			nowBundle.Rules.FormattingConstraints = ""
		case recipe.Role == "synthesis":
			synthModel := space.Config().RoleModelSpec("synthesis").Name
			if patcher := thinkstate.ResolvePatcher(space, synthModel); patcher != nil {
				nowBundle.Rules.FormattingConstraints = patcher.SystemInstructions()
			}
		case recipe.Role == "challenger":
			if chal := thinkstate.ResolveChallenger(space); chal != nil {
				chalModel := space.Config().RoleModelSpec("challenger").Name
				if patcher := chal.ChallengePatcher(chalModel); patcher != nil {
					nowBundle.Rules.FormattingConstraints = patcher.SystemInstructions()
				}
			}
		}
		return nowBundle, prov, nil
	}

	horizon, branch, graphID := c.resolveCurrentChatHorizonAndBranch(ctx, chat, recipe)
	evalAddr := *chat
	evalAddr.SubGraph.Name = branch
	evalAddr.SubGraph.GraphID = graphID

	if c.service.Dispatcher() != nil {
		if syncErr := c.service.SyncGraphContext(ctx, &evalAddr); syncErr != nil {
			c.logWarn(ctx, "failed syncing graph context during recipe simulation", "branch", branch, "error", syncErr)
		}
	}

	catalystID := recipe.CatalystNodeID
	startCursor := ""
	catalystTombstoned := false
	if catalystID != uuid.Nil() && c.service.Graph() != nil {
		nodes, err := c.service.Graph().GetNodes(ctx, &evalAddr, []string{catalystID.String()})
		if err != nil {
			c.logWarn(ctx, "failed fetching catalyst node during recipe simulation", "catalyst_id", catalystID, "error", err)
		} else if len(nodes) > 0 {
			startCursor = catalystID.String()
			if evalAddr.SubGraph.GraphID.IsZero() && !nodes[0].GraphID.IsZero() {
				evalAddr.SubGraph.GraphID = nodes[0].GraphID
			}
		} else {
			catalystTombstoned = true
			catalystID = uuid.Nil()
		}
	}

	nowBundle, _, err := c.assembler.AssembleAsNowAtCatalyst(
		ctx,
		&evalAddr,
		horizon,
		catalystID,
		startCursor,
		thinkStateName,
		space,
		effectiveReg,
	)
	if err != nil {
		return cognition.ThinkBundle{}, prov, err
	}

	if catalystTombstoned {
		if nowBundle.Trajectory.Catalyst.Content != "" {
			nowBundle.Trajectory.WorkingMemory = append(nowBundle.Trajectory.WorkingMemory, nowBundle.Trajectory.Catalyst)
		}
		nowBundle.Trajectory.Catalyst = cognition.TrajectoryEvent{
			ID:      recipe.CatalystNodeID,
			Role:    asSent.Trajectory.Catalyst.Role,
			Content: "[Tombstoned since T_sent]",
		}
	}

	if recipe.Role == "chat" {
		nowBundle.Rules.Persona = formatPersona(
			c.logger,
			space.Config().RoleSystemPrompt("chat"),
			effectiveReg.AvailableThinkStatesSummary(),
			thinkStateName,
			c.service.SourceRoot(),
		)
		nowBundle.Rules.FormattingConstraints = ""
	} else if recipe.Role != "" && recipe.Role != "manager" {
		nowBundle.Rules.Persona = space.Config().RoleSystemPrompt(recipe.Role)
		nowBundle.Rules.FormattingConstraints = ""
	}

	if len(recipe.WorkbenchFiles) > 0 {
		loadedPaths := make(map[string]bool, len(nowBundle.Workbench))
		for _, item := range nowBundle.Workbench {
			loadedPaths[item.Path] = true
		}
		reader := c.service.WorkbenchReader(&evalAddr)
		for _, wf := range recipe.WorkbenchFiles {
			if loadedPaths[wf.Path] {
				continue
			}
			data, readErr := reader.ReadFile(ctx, wf.Path)
			if readErr != nil {
				if !errors.Is(readErr, os.ErrNotExist) {
					c.logWarn(ctx, "failed reading workbench file during SimulateAsNow", "path", wf.Path, "error", readErr)
				}
				continue
			}
			content := string(data)
			nowBundle.Workbench = append(nowBundle.Workbench, cognition.WorkbenchItem{
				Path:       wf.Path,
				Content:    content,
				TokenCount: cognition.EstimateTextTokens(content),
			})
			loadedPaths[wf.Path] = true
		}
	}

	return nowBundle, prov, nil
}

// Compare loads recipeID, reconstructs the exact T_sent bundle, simulates the T_now bundle,
// and computes the structured ContextDelta (including 2-tier YAML config drift).
func (c *RecipeCompiler) Compare(
	ctx context.Context,
	chat *thinkgraph.ChatAddress,
	recipeID string,
) (*RecipeComparison, error) {
	recipe, asSent, err := c.CompileAsSent(ctx, chat, recipeID)
	if err != nil {
		return nil, err
	}

	asNow, prov, err := c.SimulateAsNow(ctx, chat, recipe)
	if err != nil {
		return nil, err
	}

	currentConfigSHA := cognition.HashTextSHA256(prov.RawYAML)
	delta := cognition.ComputeContextDelta(asSent, asNow)
	cognition.ApplyConfigProvenanceDelta(
		&delta,
		recipe.ConfigScope,
		recipe.ConfigBlobSHA,
		string(prov.Scope),
		currentConfigSHA,
	)

	return &RecipeComparison{
		Recipe:             recipe,
		AsSent:             asSent,
		AsNow:              asNow,
		CurrentConfigScope: string(prov.Scope),
		CurrentConfigSHA:   currentConfigSHA,
		Delta:              delta,
	}, nil
}