package flows

import (
	"slices"
	"strings"
	"sync"
)

// SlashCommandKind distinguishes composer route/workflow modifiers ("mode")
// from pre-populated ThinkState prompt templates ("template").
type SlashCommandKind string

const (
	SlashKindMode     SlashCommandKind = "mode"
	SlashKindTemplate SlashCommandKind = "template"
)

// SlashGateContext supplies the active ThinkState and SpaceSettings capabilities
// used to filter which slash commands are surfaced in the UI composer drawer.
type SlashGateContext struct {
	ThinkState        string
	HasChatRole       bool
	SupportsChallenge bool
	AllowGuidedEpic   bool
	AllowAgenticEpic  bool
}

// SlashCommandSpec allows a declarative YAML flow (such as a PipelineFlow) to opt into
// exposing a slash command in the UI composer without polluting internal sub-flows.
type SlashCommandSpec struct {
	Slash       string   `yaml:"slash" json:"slash"`
	Aliases     []string `yaml:"aliases,omitempty" json:"aliases,omitempty"`
	Label       string   `yaml:"label,omitempty" json:"label,omitempty"`
	Description string   `yaml:"description,omitempty" json:"description,omitempty"`
	Placeholder string   `yaml:"placeholder,omitempty" json:"placeholder,omitempty"`
	RequireArg  bool     `yaml:"require_arg,omitempty" json:"requireArg,omitempty"`
}

// SlashCommand describes a single slash-invokable workflow, role switch, subcommand group, or ThinkState template.
type SlashCommand struct {
	ID           string                      `json:"id" yaml:"id"`
	Slash        string                      `json:"slash" yaml:"slash"`
	Aliases      []string                    `json:"aliases,omitempty" yaml:"aliases,omitempty"`
	Label        string                      `json:"label" yaml:"label"`
	Description  string                      `json:"description" yaml:"description"`
	Placeholder  string                      `json:"placeholder,omitempty" yaml:"placeholder,omitempty"`
	Kind         SlashCommandKind            `json:"kind" yaml:"kind"`
	RoleOverride string                      `json:"role,omitempty" yaml:"role,omitempty"`
	FlowOverride string                      `json:"flow,omitempty" yaml:"flow,omitempty"`
	Prompt       string                      `json:"prompt,omitempty" yaml:"prompt,omitempty"`
	RequireArg   bool                        `json:"requireArg,omitempty" yaml:"require_arg,omitempty"`
	Subcommands  []SlashCommand              `json:"subcommands,omitempty" yaml:"subcommands,omitempty"`
	IsEnabled    func(SlashGateContext) bool `json:"-" yaml:"-"`
}

// Clone returns a deep copy of the SlashCommand safe for mutation or serialization.
func (c SlashCommand) Clone() SlashCommand {
	out := c
	if len(c.Aliases) > 0 {
		out.Aliases = slices.Clone(c.Aliases)
	}
	if len(c.Subcommands) > 0 {
		out.Subcommands = make([]SlashCommand, len(c.Subcommands))
		for i, sub := range c.Subcommands {
			out.Subcommands[i] = sub.Clone()
		}
	}
	return out
}

func normalizeSubcommands(parentSlash string, subs []SlashCommand) []SlashCommand {
	if len(subs) == 0 {
		return nil
	}
	out := make([]SlashCommand, 0, len(subs))
	for _, sub := range subs {
		clean := sub.Clone()
		raw := strings.TrimSpace(clean.Slash)
		if raw == "" {
			continue
		}
		// Preserve space-delimited subcommand prefixes such as "/tag set" while sanitizing tokens.
		if strings.HasPrefix(raw, parentSlash+" ") {
			subToken := strings.TrimPrefix(NormalizeSlashToken(strings.TrimSpace(raw[len(parentSlash):])), "/")
			if subToken == "" {
				continue
			}
			clean.Slash = parentSlash + " " + subToken
			if clean.ID == "" {
				clean.ID = "cmd:" + strings.TrimPrefix(parentSlash, "/") + ":" + subToken
			}
			if clean.Label == "" {
				clean.Label = subToken
			}
		} else if norm := NormalizeSlashToken(raw); norm != "" {
			clean.Slash = parentSlash + " " + strings.TrimPrefix(norm, "/")
			if clean.ID == "" {
				clean.ID = "cmd:" + strings.TrimPrefix(parentSlash, "/") + ":" + strings.TrimPrefix(norm, "/")
			}
			if clean.Label == "" {
				clean.Label = strings.TrimPrefix(norm, "/")
			}
		} else {
			continue
		}
		if clean.Kind == "" {
			clean.Kind = SlashKindMode
		}
		out = append(out, clean)
	}
	return out
}

// SlashCommandProvider is optionally implemented by Flow instances (such as PipelineFlow
// or custom Go flows) that expose slash commands to the composer.
type SlashCommandProvider interface {
	SlashCommands() []SlashCommand
}

// NormalizeSlashToken converts a raw identifier or command token (e.g. "review_tests",
// "/guided", "Spec Plan") into a canonical "/kebab-case" slash token, returning "" if invalid
// or if raw contains path separators like "/etc/hosts".
func NormalizeSlashToken(raw string) string {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	trimmed = strings.TrimPrefix(trimmed, "/")
	if trimmed == "" || strings.Contains(trimmed, "/") || strings.Contains(trimmed, "\\") {
		return ""
	}

	var sb strings.Builder
	prevHyphen := false
	for _, r := range trimmed {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			sb.WriteRune(r)
			prevHyphen = false
		case r == '-' || r == '_' || r == ' ':
			if sb.Len() > 0 && !prevHyphen {
				sb.WriteByte('-')
				prevHyphen = true
			}
		default:
			return ""
		}
	}

	slug := strings.TrimRight(sb.String(), "-")
	if slug == "" {
		return ""
	}
	return "/" + slug
}

// SlashRegistry stores ordered SlashCommands and resolves typed "/command" prefixes.
type SlashRegistry struct {
	mu       sync.RWMutex
	commands []SlashCommand
	byID     map[string]int
	bySlash  map[string]int
}

func NewSlashRegistry() *SlashRegistry {
	return &SlashRegistry{
		byID:    make(map[string]int),
		bySlash: make(map[string]int),
	}
}

var defaultSlashRegistry = NewSlashRegistry()

func init() {
	defaultSlashRegistry.Register(SlashCommand{
		ID:          "cmd:tag",
		Slash:       "/tag",
		Aliases:     []string{"/tags"},
		Label:       "Focus & Tags",
		Description: "Manage 3-speed graph tags: switch epoch subjects, add fast turn tags, pin sticky branch lenses, or arm auto-tagging.",
		Placeholder: "set <tags...> | fast <tags...> | update +add -drop | pin <tags...> | unpin <tags|all> | warm [N] [prompt]",
		Kind:        SlashKindMode,
		RequireArg:  false,
		Subcommands: []SlashCommand{
			{
				ID:          "cmd:tag:set",
				Slash:       "/tag set",
				Label:       "Switch Epoch Tags",
				Description: "Fence prior subject tags and start a new chapter/subject epoch (e.g. /tag set sinners, southern-gothic).",
				Placeholder: "Enter new epoch tags (comma-separated or [bracketed])...",
				Kind:        SlashKindMode,
				RequireArg:  true,
			},
			{
				ID:          "cmd:tag:fast",
				Slash:       "/tag fast",
				Label:       "Add Fast Turn Tags",
				Description: "Attach short-lived turn-local tags that recall context now and decay after 1-2 turns.",
				Placeholder: "Enter transient turn-local tags...",
				Kind:        SlashKindMode,
				RequireArg:  true,
			},
			{
				ID:          "cmd:tag:update",
				Slash:       "/tag update",
				Label:       "Nudge Active Tags",
				Description: "Add or drop specific tags without resetting current focus (e.g. +blues -noir).",
				Placeholder: "+tag-to-add -tag-to-drop...",
				Kind:        SlashKindMode,
				RequireArg:  true,
			},
			{
				ID:          "cmd:tag:pin",
				Slash:       "/tag pin",
				Label:       "Pin Branch Lenses",
				Description: "Pin sticky branch tags (e.g. film, auth) that persist across topic switches and digest horizons.",
				Placeholder: "Enter sticky tags to pin on this branch...",
				Kind:        SlashKindMode,
				RequireArg:  true,
			},
			{
				ID:          "cmd:tag:unpin",
				Slash:       "/tag unpin",
				Label:       "Unpin Branch Lenses",
				Description: "Unpin specific sticky tags (or 'all') on this branch.",
				Placeholder: "Enter pinned tags to remove (or 'all')...",
				Kind:        SlashKindMode,
				RequireArg:  true,
			},
			{
				ID:          "cmd:tag:warm",
				Slash:       "/tag warm",
				Label:       "Warm-In Auto-Tagging (3 Turns)",
				Description: "Arm live 3-speed tag evaluation on the next N turns (default 3; 0 to turn off).",
				Placeholder: "Optional: [turns] and/or your next message to start warming immediately...",
				Kind:        SlashKindMode,
				RequireArg:  false,
			},
		},
	})
}

// DefaultSlashRegistry returns the process-wide SlashRegistry where built-in Go flows
// and timeline commands self-register during package initialization.
func DefaultSlashRegistry() *SlashRegistry {
	return defaultSlashRegistry
}

// Register adds or updates a SlashCommand. Canonical slashes update matching entries in-place,
// while secondary aliases never clobber an already-registered primary command.
func (r *SlashRegistry) Register(cmd SlashCommand) {
	if r == nil {
		return
	}
	canonical := NormalizeSlashToken(cmd.Slash)
	if canonical == "" {
		return
	}
	cmd.Slash = canonical
	if cmd.ID == "" {
		cmd.ID = "cmd:" + strings.TrimPrefix(canonical, "/")
	}
	if cmd.Label == "" {
		cmd.Label = strings.TrimPrefix(canonical, "/")
	}
	if cmd.Kind == "" {
		if strings.TrimSpace(cmd.Prompt) != "" {
			cmd.Kind = SlashKindTemplate
		} else {
			cmd.Kind = SlashKindMode
		}
	}
	cmd.Subcommands = normalizeSubcommands(canonical, cmd.Subcommands)

	var normAliases []string
	seenAlias := map[string]bool{canonical: true}
	for _, rawAlias := range cmd.Aliases {
		norm := NormalizeSlashToken(rawAlias)
		if norm != "" && !seenAlias[norm] {
			seenAlias[norm] = true
			normAliases = append(normAliases, norm)
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	targetIdx := -1
	if idx, exists := r.byID[cmd.ID]; exists {
		targetIdx = idx
	} else if idx, exists := r.bySlash[canonical]; exists {
		targetIdx = idx
	}

	var filteredAliases []string
	for _, alias := range normAliases {
		if ownerIdx, taken := r.bySlash[alias]; !taken || ownerIdx == targetIdx {
			filteredAliases = append(filteredAliases, alias)
		}
	}
	cmd.Aliases = filteredAliases

	if targetIdx >= 0 {
		prev := r.commands[targetIdx]
		if cmd.IsEnabled == nil {
			cmd.IsEnabled = prev.IsEnabled
		}
		delete(r.bySlash, prev.Slash)
		for _, oldAlias := range prev.Aliases {
			if r.bySlash[oldAlias] == targetIdx {
				delete(r.bySlash, oldAlias)
			}
		}
		r.commands[targetIdx] = cmd.Clone()
	} else {
		targetIdx = len(r.commands)
		r.commands = append(r.commands, cmd.Clone())
	}

	r.byID[cmd.ID] = targetIdx
	r.bySlash[canonical] = targetIdx
	for _, alias := range cmd.Aliases {
		r.bySlash[alias] = targetIdx
	}
}

// Clone returns an isolated copy of the SlashRegistry.
func (r *SlashRegistry) Clone() *SlashRegistry {
	out := NewSlashRegistry()
	if r == nil {
		return out
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, cmd := range r.commands {
		out.Register(cmd.Clone())
	}
	return out
}

// All returns all registered SlashCommands in registration order.
func (r *SlashRegistry) All() []SlashCommand {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]SlashCommand, len(r.commands))
	for i, cmd := range r.commands {
		out[i] = cmd.Clone()
	}
	return out
}

// Available returns the SlashCommands enabled under the given SlashGateContext.
func (r *SlashRegistry) Available(ctx SlashGateContext) []SlashCommand {
	if r == nil {
		return []SlashCommand{}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]SlashCommand, 0, len(r.commands))
	for _, cmd := range r.commands {
		if cmd.IsEnabled != nil && !cmd.IsEnabled(ctx) {
			continue
		}
		cloned := cmd.Clone()
		if len(cloned.Subcommands) > 0 {
			enabledSubs := make([]SlashCommand, 0, len(cloned.Subcommands))
			for _, sub := range cloned.Subcommands {
				if sub.IsEnabled == nil || sub.IsEnabled(ctx) {
					enabledSubs = append(enabledSubs, sub)
				}
			}
			cloned.Subcommands = enabledSubs
		}
		out = append(out, cloned)
	}
	return out
}

// MatchInput checks whether raw begins with a registered "/command" (or "/alias") token.
// File paths such as "/etc/hosts" and bare RequireArg commands without arguments return matched=false.
func (r *SlashRegistry) MatchInput(raw string) (cmd SlashCommand, remainder string, matched bool) {
	if r == nil {
		return SlashCommand{}, "", false
	}
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "/") {
		return SlashCommand{}, "", false
	}

	var token, rest string
	if idx := strings.IndexAny(trimmed, " \t\r\n"); idx >= 0 {
		token = trimmed[:idx]
		rest = strings.TrimSpace(trimmed[idx:])
	} else {
		token = trimmed
	}

	lookup := NormalizeSlashToken(token)
	if lookup == "" {
		return SlashCommand{}, "", false
	}

	r.mu.RLock()
	cmdIdx, ok := r.bySlash[lookup]
	if !ok {
		r.mu.RUnlock()
		return SlashCommand{}, "", false
	}
	found := r.commands[cmdIdx].Clone()
	r.mu.RUnlock()

	if found.RequireArg && rest == "" {
		return SlashCommand{}, "", false
	}
	return found, rest, true
}