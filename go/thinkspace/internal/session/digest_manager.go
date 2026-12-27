package session

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"text/template"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// DigestObserver notifies listeners (such as the WebSocket API layer) whenever new main-track
// memory digests are committed manually or via background sliding-window compression.
type DigestObserver func(address *thinkgraph.ChatAddress, digests []thinkgraph.DigestMeta)

type DigestConfig struct {
	ManualPrompt     string `yaml:"manual_prompt"`
	BackgroundPrompt string `yaml:"background_prompt"`
}

// HorizonStore abstracts persistent memory-compression watermarks on a chat session.
type HorizonStore interface {
	ActiveThinkState() string
	DigestionHorizon() uuid.UUID
	EvaluationHorizon() uuid.UUID
	SetEvaluationHorizon(ctx context.Context, id uuid.UUID) error
	SetDigestionHorizon(ctx context.Context, id uuid.UUID) error
}

type DigestManager struct {
	logger     *slog.Logger
	client     llm.ModelClient
	config     DigestConfig
	observerMu sync.RWMutex
	observer   DigestObserver
}

func NewDigestManager(logger *slog.Logger, client llm.ModelClient, config DigestConfig) *DigestManager {
	return &DigestManager{
		logger: logger,
		client: client,
		config: config,
	}
}

func (m *DigestManager) SetObserver(obs DigestObserver) {
	if m == nil {
		return
	}
	m.observerMu.Lock()
	m.observer = obs
	m.observerMu.Unlock()
}

func (m *DigestManager) notifyObserver(address *thinkgraph.ChatAddress, digests []thinkgraph.DigestMeta) {
	if m == nil || address == nil || len(digests) == 0 {
		return
	}
	m.observerMu.RLock()
	obs := m.observer
	m.observerMu.RUnlock()
	if obs != nil {
		obs(address, digests)
	}
}

// ForSession binds a stateless DigestManager to a specific session's HorizonStore,
// returning a SessionDigestor that implements turn.DigestCommitter and turn.DigestionTrigger.
func (m *DigestManager) ForSession(store HorizonStore, registry *config.Registry, svc *thinkspace.Service) *SessionDigestor {
	return &SessionDigestor{
		manager:  m,
		store:    store,
		registry: registry,
		service:  svc,
		launchFn: func(fn func()) { go fn() },
	}
}

// SessionDigestor coordinates manual digest commits and threshold-driven background
// memory compression for a single chat session.
type SessionDigestor struct {
	manager  *DigestManager
	store    HorizonStore
	registry *config.Registry
	service  *thinkspace.Service
	launchFn func(func())
	inFlight atomic.Bool
}

// SetRunner overrides the background goroutine launcher (useful for deterministic unit tests).
func (d *SessionDigestor) SetRunner(launchFn func(func())) {
	if launchFn != nil {
		d.launchFn = launchFn
	}
}

// CommitDigest implements turn.DigestCommitter.
func (d *SessionDigestor) CommitDigest(
	ctx context.Context,
	address *thinkgraph.ChatAddress,
	topicName string,
	tags []string,
	isSticky bool,
	instruction string,
	contextData string,
	thinkBundle *cognition.ThinkBundle,
) error {
	if d == nil || d.manager == nil {
		return fmt.Errorf("digest manager is nil")
	}
	if d.store == nil || d.registry == nil {
		return fmt.Errorf("session digestor is not bound to a session store or registry")
	}

	activeState := d.store.ActiveThinkState()
	thinkState, ok := d.registry.GetThinkState(activeState)
	if !ok {
		return fmt.Errorf("think state configuration not found: %s", activeState)
	}

	var workbench []cognition.WorkbenchItem
	var mapbook cognition.Mapbook
	if thinkBundle != nil {
		workbench = thinkBundle.Workbench
		mapbook = thinkBundle.Mapbook
	}

	tsCfg := thinkState.Config()
	meta, err := d.manager.CreateManualDigestReturningMeta(
		ctx,
		d.service,
		address,
		topicName,
		tags,
		isSticky,
		instruction,
		contextData,
		workbench,
		mapbook,
		tsCfg.RoleModelSpec("memory_distiller"),
		tsCfg.RoleSystemPrompt("memory_distiller"),
	)
	if err != nil {
		return err
	}
	d.manager.notifyObserver(address, []thinkgraph.DigestMeta{meta})
	return nil
}

func isTopologyOnlyEvent(evType thinkgraph.EventType) bool {
	return evType == thinkgraph.EventBranchAnchor ||
		evType == thinkgraph.EventBranchFork ||
		evType == thinkgraph.EventBranchJoin ||
		evType == thinkgraph.EventThinkStateTransition
}

// EvaluateAndTrigger implements turn.DigestionTrigger.
func (d *SessionDigestor) EvaluateAndTrigger(ctx context.Context, address *thinkgraph.ChatAddress, memoryConfig thinkstate.MemoryConfig) {
	if d == nil || d.manager == nil || d.store == nil || d.service == nil || address == nil {
		return
	}
	if thinkgraph.IsAsideSubGraph(address.SubGraph.Name) ||
		thinkgraph.IsFlowSubGraph(address.SubGraph.Name) ||
		thinkgraph.IsEpicSubGraph(address.SubGraph.Name) {
		return
	}

	graphRepository := d.service.Graph()
	if graphRepository == nil {
		return
	}

	if !d.inFlight.CompareAndSwap(false, true) {
		return
	}
	releaseOnEarlyReturn := true
	defer func() {
		if releaseOnEarlyReturn {
			d.inFlight.Store(false)
		}
	}()

	if memoryConfig.TriggerThreshold <= 0 {
		memoryConfig.TriggerThreshold = 12
	}
	if memoryConfig.MaxVolatile <= 0 {
		memoryConfig.MaxVolatile = 20
	}
	if memoryConfig.ActiveBuffer <= 0 {
		memoryConfig.ActiveBuffer = 6
	}

	traversalEngine := thinkgraph.NewTraversalEngine(graphRepository)
	timeline, err := traversalEngine.GetFullTimeline(ctx, address)
	if err != nil {
		if d.manager.logger != nil {
			d.manager.logger.WarnContext(ctx, "failed to load timeline for digestion evaluation", "error", err)
		}
		return
	}
	if len(timeline) == 0 {
		return
	}

	digestionHorizon := d.store.DigestionHorizon()
	evaluationHorizon := d.store.EvaluationHorizon()

	horizonIndex, evalIndex := -1, -1
	for i, ev := range timeline {
		if digestionHorizon != uuid.Nil() && ev.ID == digestionHorizon {
			horizonIndex = i
		}
		if evaluationHorizon != uuid.Nil() && ev.ID == evaluationHorizon {
			evalIndex = i
		}
	}

	var sliceAfterHorizon []thinkgraph.Node
	if horizonIndex >= 0 && horizonIndex+1 < len(timeline) {
		sliceAfterHorizon = timeline[horizonIndex+1:]
	} else if horizonIndex == -1 {
		sliceAfterHorizon = timeline
	}

	var volatileEvents []thinkgraph.Event
	for _, n := range sliceAfterHorizon {
		if isTopologyOnlyEvent(n.Type) {
			continue
		}
		volatileEvents = append(volatileEvents, n.Event)
	}

	if len(volatileEvents) == 0 {
		return
	}

	forceDigest := false
	if len(volatileEvents) >= memoryConfig.MaxVolatile {
		forceDigest = true
	} else if len(volatileEvents) >= memoryConfig.TriggerThreshold {
		if evalIndex != -1 {
			substantiveSinceEval := 0
			for _, n := range timeline[evalIndex+1:] {
				if !isTopologyOnlyEvent(n.Type) {
					substantiveSinceEval++
				}
			}
			if substantiveSinceEval < 4 {
				return
			}
		}
	} else {
		return
	}

	splitIndex := len(volatileEvents) - memoryConfig.ActiveBuffer
	if splitIndex <= 0 {
		return
	}

	targetWindow := volatileEvents[:splitIndex]
	activeBuffer := volatileEvents[splitIndex:]
	newEvalHorizonEvent := timeline[len(timeline)-1]
	targetWindowHorizonEvent := targetWindow[len(targetWindow)-1]

	if err := d.store.SetEvaluationHorizon(ctx, newEvalHorizonEvent.ID); err != nil && d.manager.logger != nil {
		d.manager.logger.ErrorContext(ctx, "failed to flush evaluation horizon metadata", "error", err)
	}

	releaseOnEarlyReturn = false
	d.launchFn(func() {
		defer d.inFlight.Store(false)
		d.executeBackgroundDigestion(address, targetWindow, activeBuffer, forceDigest, targetWindowHorizonEvent.ID)
	})
}

func (d *SessionDigestor) executeBackgroundDigestion(
	address *thinkgraph.ChatAddress,
	targetWindow []thinkgraph.Event,
	activeBuffer []thinkgraph.Event,
	forceDigest bool,
	targetWindowHorizonEventID uuid.UUID,
) {
	bgCtx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	effectiveReg := bundle.ResolveEffectiveRegistry(d.registry, d.service, address)
	if effectiveReg == nil {
		return
	}

	activeThinkState := d.store.ActiveThinkState()
	thinkState, ok := effectiveReg.GetThinkState(activeThinkState)
	if !ok {
		return
	}

	tsCfg := thinkState.Config()
	created, digestErr := d.manager.CreateBackgroundDigests(
		bgCtx,
		d.service,
		address,
		targetWindow,
		activeBuffer,
		forceDigest,
		tsCfg.RoleModelSpec("memory_distiller"),
		tsCfg.RoleSystemPrompt("memory_distiller"),
	)
	if digestErr != nil {
		if d.manager.logger != nil {
			d.manager.logger.ErrorContext(bgCtx, "background digestion failed", "error", digestErr)
		}
		return
	}

	if len(created) > 0 {
		if flushErr := d.store.SetDigestionHorizon(bgCtx, targetWindowHorizonEventID); flushErr != nil && d.manager.logger != nil {
			d.manager.logger.ErrorContext(bgCtx, "failed to flush digestion horizon metadata", "error", flushErr)
		}

		commitMsg := fmt.Sprintf("digest(background): compressed %d event(s) into %d digest(s)", len(targetWindow), len(created))
		if _, archiveErr := d.service.ArchiveLedger(bgCtx, address, commitMsg); archiveErr != nil && d.manager.logger != nil {
			d.manager.logger.WarnContext(bgCtx, "failed archiving background digest to chats git timeline", "error", archiveErr)
		}

		d.manager.notifyObserver(address, created)
	}
}

func normalizeDigestTags(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(raw))
	var out []string
	for _, t := range raw {
		norm := strings.ToLower(strings.TrimSpace(t))
		norm = strings.TrimPrefix(norm, "#")
		if norm == "" || seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
	}
	return out
}

func (m *DigestManager) existingCanonicalTags(ctx context.Context, svc *thinkspace.Service, chatSession *thinkgraph.ChatAddress) []string {
	if svc == nil || svc.Graph() == nil || chatSession == nil {
		return nil
	}
	digests, err := svc.Graph().GetDigests(ctx, chatSession)
	if err != nil {
		if m.logger != nil {
			m.logger.WarnContext(ctx, "failed fetching existing digests for tag reuse", "error", err)
		}
		return nil
	}
	seen := make(map[string]bool)
	var tags []string
	for _, d := range digests {
		for _, t := range d.Tags {
			norm := strings.ToLower(strings.TrimSpace(t))
			if norm != "" && !seen[norm] {
				seen[norm] = true
				tags = append(tags, norm)
			}
		}
	}
	sort.Strings(tags)
	return tags
}

func (m *DigestManager) CreateManualDigest(
	ctx context.Context,
	svc *thinkspace.Service,
	chatSession *thinkgraph.ChatAddress,
	topicName string,
	tags []string,
	isSticky bool,
	instruction string,
	contextData string,
	workbench []cognition.WorkbenchItem,
	mapbook cognition.Mapbook,
	model thinkstate.ModelSpec,
	basePersona string,
) error {
	_, err := m.CreateManualDigestReturningMeta(
		ctx,
		svc,
		chatSession,
		topicName,
		tags,
		isSticky,
		instruction,
		contextData,
		workbench,
		mapbook,
		model,
		basePersona,
	)
	return err
}

func (m *DigestManager) CreateManualDigestReturningMeta(
	ctx context.Context,
	svc *thinkspace.Service,
	chatSession *thinkgraph.ChatAddress,
	topicName string,
	tags []string,
	isSticky bool,
	instruction string,
	contextData string,
	workbench []cognition.WorkbenchItem,
	mapbook cognition.Mapbook,
	model thinkstate.ModelSpec,
	basePersona string,
) (thinkgraph.DigestMeta, error) {
	if m.client == nil {
		return thinkgraph.DigestMeta{}, fmt.Errorf("model client is nil")
	}
	if svc == nil {
		return thinkgraph.DigestMeta{}, fmt.Errorf("workspace service is nil")
	}
	if strings.TrimSpace(m.config.ManualPrompt) == "" {
		return thinkgraph.DigestMeta{}, fmt.Errorf("digest manual_prompt configuration is empty")
	}

	if m.logger != nil {
		m.logger.InfoContext(ctx, "Creating manual context digest", "topic", topicName, "is_sticky", isSticky, "model", model.Name, "thinking", model.Thinking)
	}

	tmpl, err := template.New("manual").Parse(m.config.ManualPrompt)
	if err != nil {
		return thinkgraph.DigestMeta{}, fmt.Errorf("failed to parse manual digest prompt: %w", err)
	}

	var promptBuf bytes.Buffer
	if err := tmpl.Execute(&promptBuf, map[string]string{
		"TopicName":   topicName,
		"Instruction": instruction,
		"Context":     contextData,
	}); err != nil {
		return thinkgraph.DigestMeta{}, fmt.Errorf("failed to execute manual digest prompt: %w", err)
	}

	thinkBundle := cognition.ThinkBundle{
		Rules: cognition.SystemRules{
			Persona: basePersona,
		},
		Mapbook: mapbook,
		Trajectory: cognition.Trajectory{
			Catalyst: cognition.TrajectoryEvent{
				Role:    "user",
				Content: promptBuf.String(),
			},
		},
		Workbench: workbench,
	}

	stream := m.client.GenerateContentStream(ctx, model, thinkBundle, nil, thinkstate.Config{})
	var summaryBuilder strings.Builder

	for chunk, err := range stream {
		if err != nil {
			return thinkgraph.DigestMeta{}, fmt.Errorf("manual digest generation failed: %w", err)
		}
		summaryBuilder.WriteString(chunk.Text)
	}

	summary := strings.TrimSpace(summaryBuilder.String())
	if summary == "" {
		return thinkgraph.DigestMeta{}, fmt.Errorf("manual digest generation returned empty string")
	}

	meta, err := svc.AppendDigestWithKindReturningMeta(
		ctx,
		chatSession,
		thinkgraph.DigestKindMain,
		topicName,
		summary,
		normalizeDigestTags(tags),
		isSticky,
		nil,
	)
	if err != nil {
		return thinkgraph.DigestMeta{}, err
	}

	topic := strings.TrimSpace(topicName)
	if topic == "" {
		topic = "manual"
	}
	commitMsg := fmt.Sprintf("digest(%s): %s", topic, strings.TrimSpace(instruction))
	if _, archiveErr := svc.ArchiveLedger(ctx, chatSession, commitMsg); archiveErr != nil && m.logger != nil {
		m.logger.WarnContext(ctx, "failed archiving manual digest to chats git timeline", "topic", topic, "error", archiveErr)
	}

	return meta, nil
}

type generatedDigest struct {
	TopicName string   `json:"topic_name"`
	Tags      []string `json:"tags"`
	Summary   string   `json:"summary"`
}

type backgroundDigestResponse struct {
	Thought string            `json:"thought,omitempty"`
	Digests []generatedDigest `json:"digests"`
}

// DistillEvents runs structured memory distillation with DigestKindMain by default.
func (m *DigestManager) DistillEvents(
	ctx context.Context,
	svc *thinkspace.Service,
	chatSession *thinkgraph.ChatAddress,
	targetWindow []thinkgraph.Event,
	activeBuffer []thinkgraph.Event,
	force bool,
	model thinkstate.ModelSpec,
	basePersona string,
) ([]thinkgraph.DigestMeta, error) {
	return m.DistillEventsWithKind(
		ctx,
		svc,
		chatSession,
		thinkgraph.DigestKindMain,
		targetWindow,
		activeBuffer,
		force,
		model,
		basePersona,
	)
}

// DistillEventsWithKind runs structured memory distillation over targetWindow and persists
// the resulting DigestMeta records with the specified DigestKind ("main" or "aside").
func (m *DigestManager) DistillEventsWithKind(
	ctx context.Context,
	svc *thinkspace.Service,
	chatSession *thinkgraph.ChatAddress,
	kind thinkgraph.DigestKind,
	targetWindow []thinkgraph.Event,
	activeBuffer []thinkgraph.Event,
	force bool,
	model thinkstate.ModelSpec,
	basePersona string,
) ([]thinkgraph.DigestMeta, error) {
	if len(targetWindow) == 0 {
		return nil, nil
	}
	if m == nil || m.client == nil {
		return nil, fmt.Errorf("model client is nil")
	}
	if svc == nil {
		return nil, fmt.Errorf("workspace service is nil")
	}

	promptTmplStr := strings.TrimSpace(m.config.BackgroundPrompt)
	if promptTmplStr == "" {
		promptTmplStr = "Distill the following conversation events into concise, tagged memory digests.\nExisting Tags: {{.ExistingTags}}\nEvents:\n{{.TargetWindow}}"
	}

	var targetSb strings.Builder
	var targetIDs []uuid.UUID
	for _, ev := range targetWindow {
		if isTopologyOnlyEvent(ev.Type) {
			continue
		}
		fmt.Fprintf(&targetSb, "[%s]: %s\n", ev.Type, ev.Content)
		targetIDs = append(targetIDs, ev.ID)
	}
	if len(targetIDs) == 0 {
		return nil, nil
	}

	if m.logger != nil {
		m.logger.InfoContext(ctx, "Creating context digest", "kind", kind, "events", len(targetIDs), "forced", force, "model", model.Name, "thinking", model.Thinking)
	}

	var bufferSb strings.Builder
	for _, ev := range activeBuffer {
		if isTopologyOnlyEvent(ev.Type) {
			continue
		}
		fmt.Fprintf(&bufferSb, "[%s]: %s\n", ev.Type, ev.Content)
	}

	existingTags := m.existingCanonicalTags(ctx, svc, chatSession)
	existingTagsStr := "None yet"
	if len(existingTags) > 0 {
		existingTagsStr = strings.Join(existingTags, ", ")
	}

	tmpl, err := template.New("background").Parse(promptTmplStr)
	if err != nil {
		return nil, fmt.Errorf("failed to parse background digest prompt: %w", err)
	}

	var promptBuf bytes.Buffer
	if err := tmpl.Execute(&promptBuf, map[string]string{
		"TargetWindow": targetSb.String(),
		"ActiveBuffer": bufferSb.String(),
		"ExistingTags": existingTagsStr,
	}); err != nil {
		return nil, fmt.Errorf("failed to execute background digest prompt: %w", err)
	}

	prompt := promptBuf.String()
	if len(existingTags) > 0 && !strings.Contains(promptTmplStr, ".ExistingTags") {
		prompt += fmt.Sprintf("\n\nExisting Canonical Tags (reuse whenever applicable): %s", existingTagsStr)
	}

	schemaInstruction := "\n\n[FORMATTING]: You MUST reply with ONLY a JSON object matching this schema: {\"thought\": \"...\", \"digests\": [{\"topic_name\": \"...\", \"tags\": [\"...\"], \"summary\": \"...\"}]}"

	thinkBundle := cognition.ThinkBundle{
		Rules: cognition.SystemRules{
			Persona: basePersona + schemaInstruction,
		},
		Trajectory: cognition.Trajectory{
			Catalyst: cognition.TrajectoryEvent{
				Role:    "user",
				Content: prompt,
			},
		},
	}

	stream := m.client.GenerateContentStream(ctx, model, thinkBundle, nil, thinkstate.Config{})
	var jsonBuilder strings.Builder

	for chunk, err := range stream {
		if err != nil {
			return nil, fmt.Errorf("background digest generation failed: %w", err)
		}
		jsonBuilder.WriteString(chunk.Text)
	}

	rawResponse := strings.TrimSpace(jsonBuilder.String())

	healer := llm.GetHealerForModel(model.Name)
	if healer != nil {
		healed, modified := healer.Heal(rawResponse)
		if modified {
			rawResponse = healed
		}
	}

	var response backgroundDigestResponse
	if err := json.Unmarshal([]byte(rawResponse), &response); err != nil {
		return nil, fmt.Errorf("failed to parse background digest JSON: %w (raw: %s)", err, rawResponse)
	}

	normalizedKind := thinkgraph.NormalizeDigestKind(kind)
	var created []thinkgraph.DigestMeta
	for _, d := range response.Digests {
		if strings.TrimSpace(d.Summary) == "" {
			continue
		}
		meta, appendErr := svc.AppendDigestWithKindReturningMeta(
			ctx,
			chatSession,
			normalizedKind,
			d.TopicName,
			d.Summary,
			normalizeDigestTags(d.Tags),
			false,
			targetIDs,
		)
		if appendErr != nil {
			return created, fmt.Errorf("failed to append background digest: %w", appendErr)
		}
		created = append(created, meta)
	}

	return created, nil
}

func (m *DigestManager) CreateBackgroundDigests(
	ctx context.Context,
	svc *thinkspace.Service,
	chatSession *thinkgraph.ChatAddress,
	targetWindow []thinkgraph.Event,
	activeBuffer []thinkgraph.Event,
	force bool,
	model thinkstate.ModelSpec,
	basePersona string,
) ([]thinkgraph.DigestMeta, error) {
	if strings.TrimSpace(m.config.BackgroundPrompt) == "" {
		return nil, fmt.Errorf("digest background_prompt configuration is empty")
	}
	return m.DistillEventsWithKind(
		ctx,
		svc,
		chatSession,
		thinkgraph.DigestKindMain,
		targetWindow,
		activeBuffer,
		force,
		model,
		basePersona,
	)
}

func (m *DigestManager) CreateBackgroundDigest(
	ctx context.Context,
	svc *thinkspace.Service,
	chatSession *thinkgraph.ChatAddress,
	targetWindow []thinkgraph.Event,
	activeBuffer []thinkgraph.Event,
	force bool,
	model thinkstate.ModelSpec,
	basePersona string,
) (int, error) {
	created, err := m.CreateBackgroundDigests(ctx, svc, chatSession, targetWindow, activeBuffer, force, model, basePersona)
	return len(created), err
}
