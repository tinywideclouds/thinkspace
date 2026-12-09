package session

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"text/template"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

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
	logger *slog.Logger
	client llm.ModelClient
	config DigestConfig
}

func NewDigestManager(logger *slog.Logger, client llm.ModelClient, config DigestConfig) *DigestManager {
	return &DigestManager{
		logger: logger,
		client: client,
		config: config,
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
	bundle *cognition.ThinkBundle,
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
	if bundle != nil {
		workbench = bundle.Workbench
		mapbook = bundle.Mapbook
	}

	tsCfg := thinkState.Config()
	return d.manager.CreateManualDigest(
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
}

// EvaluateAndTrigger implements turn.DigestionTrigger.
func (d *SessionDigestor) EvaluateAndTrigger(ctx context.Context, address *thinkgraph.ChatAddress, memoryConfig thinkstate.MemoryConfig) {
	if d == nil || d.manager == nil || d.store == nil || d.service == nil {
		return
	}
	graphRepository := d.service.Graph()
	if graphRepository == nil {
		return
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

	var volatileEvents []thinkgraph.Event
	horizonIndex, evalIndex := -1, -1

	for i, ev := range timeline {
		if ev.ID == digestionHorizon {
			horizonIndex = i
		}
		if ev.ID == evaluationHorizon {
			evalIndex = i
		}
	}

	if horizonIndex >= 0 && horizonIndex+1 < len(timeline) {
		for _, n := range timeline[horizonIndex+1:] {
			volatileEvents = append(volatileEvents, n.Event)
		}
	} else if horizonIndex == -1 {
		for _, n := range timeline {
			volatileEvents = append(volatileEvents, n.Event)
		}
	}

	if len(volatileEvents) == 0 {
		return
	}

	forceDigest := false
	if len(volatileEvents) >= memoryConfig.MaxVolatile {
		forceDigest = true
	} else if len(volatileEvents) >= memoryConfig.TriggerThreshold {
		evalDistance := len(timeline) - 1 - evalIndex
		if evalIndex != -1 && evalDistance < 4 {
			return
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

	d.launchFn(func() {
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

	if d.registry == nil {
		return
	}

	activeThinkState := d.store.ActiveThinkState()
	thinkState, ok := d.registry.GetThinkState(activeThinkState)
	if !ok {
		return
	}

	tsCfg := thinkState.Config()
	count, digestErr := d.manager.CreateBackgroundDigest(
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

	if count > 0 {
		if flushErr := d.store.SetDigestionHorizon(bgCtx, targetWindowHorizonEventID); flushErr != nil && d.manager.logger != nil {
			d.manager.logger.ErrorContext(bgCtx, "failed to flush digestion horizon metadata", "error", flushErr)
		}

		commitMsg := fmt.Sprintf("digest(background): compressed %d event(s) into %d digest(s)", len(targetWindow), count)
		if _, archiveErr := d.service.ArchiveLedger(bgCtx, address, commitMsg); archiveErr != nil && d.manager.logger != nil {
			d.manager.logger.WarnContext(bgCtx, "failed archiving background digest to chats git timeline", "error", archiveErr)
		}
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
	if m.client == nil {
		return fmt.Errorf("model client is nil")
	}
	if svc == nil {
		return fmt.Errorf("workspace service is nil")
	}
	if strings.TrimSpace(m.config.ManualPrompt) == "" {
		return fmt.Errorf("digest manual_prompt configuration is empty")
	}

	if m.logger != nil {
		m.logger.InfoContext(ctx, "Creating manual context digest", "topic", topicName, "is_sticky", isSticky, "model", model.Name, "thinking", model.Thinking)
	}

	tmpl, err := template.New("manual").Parse(m.config.ManualPrompt)
	if err != nil {
		return fmt.Errorf("failed to parse manual digest prompt: %w", err)
	}

	var promptBuf bytes.Buffer
	if err := tmpl.Execute(&promptBuf, map[string]string{
		"TopicName":   topicName,
		"Instruction": instruction,
		"Context":     contextData,
	}); err != nil {
		return fmt.Errorf("failed to execute manual digest prompt: %w", err)
	}

	bundle := cognition.ThinkBundle{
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

	stream := m.client.GenerateContentStream(ctx, model, bundle, nil, thinkstate.Config{})
	var summaryBuilder strings.Builder

	for chunk, err := range stream {
		if err != nil {
			return fmt.Errorf("manual digest generation failed: %w", err)
		}
		summaryBuilder.WriteString(chunk.Text)
	}

	summary := strings.TrimSpace(summaryBuilder.String())
	if summary == "" {
		return fmt.Errorf("manual digest generation returned empty string")
	}

	if err := svc.AppendDigest(ctx, chatSession, topicName, summary, normalizeDigestTags(tags), isSticky, nil); err != nil {
		return err
	}

	topic := strings.TrimSpace(topicName)
	if topic == "" {
		topic = "manual"
	}
	commitMsg := fmt.Sprintf("digest(%s): %s", topic, strings.TrimSpace(instruction))
	if _, archiveErr := svc.ArchiveLedger(ctx, chatSession, commitMsg); archiveErr != nil && m.logger != nil {
		m.logger.WarnContext(ctx, "failed archiving manual digest to chats git timeline", "topic", topic, "error", archiveErr)
	}

	return nil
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

// DistillEvents runs structured memory distillation over targetWindow and persists the resulting
// DigestMeta records onto chatSession, returning the newly created digests.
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

	if m.logger != nil {
		m.logger.InfoContext(ctx, "Creating context digest", "events", len(targetWindow), "forced", force, "model", model.Name, "thinking", model.Thinking)
	}

	var targetSb strings.Builder
	var targetIDs []uuid.UUID
	for _, ev := range targetWindow {
		targetSb.WriteString(fmt.Sprintf("[%s]: %s\n", ev.Type, ev.Content))
		targetIDs = append(targetIDs, ev.ID)
	}

	var bufferSb strings.Builder
	for _, ev := range activeBuffer {
		bufferSb.WriteString(fmt.Sprintf("[%s]: %s\n", ev.Type, ev.Content))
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

	bundle := cognition.ThinkBundle{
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

	stream := m.client.GenerateContentStream(ctx, model, bundle, nil, thinkstate.Config{})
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

	var created []thinkgraph.DigestMeta
	for _, d := range response.Digests {
		if strings.TrimSpace(d.Summary) == "" {
			continue
		}
		meta, appendErr := svc.AppendDigestReturningMeta(
			ctx,
			chatSession,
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
	if strings.TrimSpace(m.config.BackgroundPrompt) == "" {
		return 0, fmt.Errorf("digest background_prompt configuration is empty")
	}
	created, err := m.DistillEvents(ctx, svc, chatSession, targetWindow, activeBuffer, force, model, basePersona)
	return len(created), err
}
