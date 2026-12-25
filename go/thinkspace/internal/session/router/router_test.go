package router_test

import (
	"context"
	"testing"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/router"
)

func sampleModelsConfig() config.ModelsConfig {
	return config.ModelsConfig{
		ModelTiers: map[string]string{
			"fast": "gemini/helium",
			"chat": "gemini/neon",
			"deep": "gemini/carbon",
		},
		Intentions: map[string]config.IntentionSpec{
			router.IntentionQuickExchange: {Model: "chat", Thinking: "low", BundleStrategy: "short"},
			router.IntentionSimpleChat:    {Model: "chat", Thinking: "low", BundleStrategy: "medium"},
			router.IntentionArchitect:     {Model: "deep", Thinking: "high", BundleStrategy: "long"},
		},
	}
}

func TestNoopRouter_ReturnsZeroDecision(t *testing.T) {
	r := router.Resolve("off")
	if r.Mode() != router.ModeOff {
		t.Fatalf("expected mode 'off', got %q", r.Mode())
	}
	dec := r.Route(context.Background(), router.RouteRequest{
		Prompt:      "What does sync.Once do?",
		HasChatRole: true,
		Models:      sampleModelsConfig(),
	})
	if dec.Intention != "" || dec.Role != "" || dec.RouterMode != "" {
		t.Errorf("expected empty decision from NoopRouter, got %+v", dec)
	}
}

func TestDeterministicRouter_ColdQuickExchangeGroundedSimpleChatAndWarmCacheHysteresis(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 24, 22, 0, 0, 0, time.UTC)
	models := sampleModelsConfig()
	det := router.NewDeterministicRouter()

	// 1. Cold cache + standalone syntax question -> quick_exchange (short)
	coldQuick := det.Route(ctx, router.RouteRequest{
		Prompt:      "What is the zero value of sync.Map in Go?",
		ThinkState:  "golang",
		HasChatRole: true,
		Models:      models,
		Now:         now,
	})
	if coldQuick.Intention != router.IntentionQuickExchange || coldQuick.Role != "chat" || coldQuick.CacheAffinityHit {
		t.Fatalf("expected cold standalone question to route to quick_exchange, got %+v", coldQuick)
	}

	// 2. Attached !f workbench file -> simple_chat (medium) even when short and concise
	withFile := det.Route(ctx, router.RouteRequest{
		Prompt:      "Summarize this file",
		ThinkState:  "golang",
		HasChatRole: true,
		ContextSources: []cognition.ContextSource{
			{Kind: "file", Title: "server.go", URL: "fs://main/src/server.go"},
		},
		Models: models,
		Now:    now,
	})
	if withFile.Intention != router.IntentionSimpleChat {
		t.Errorf("expected !f file attachment to route to simple_chat, got %+v", withFile)
	}

	// 3. Explicit workspace path reference -> simple_chat (medium)
	withPath := det.Route(ctx, router.RouteRequest{
		Prompt:      "How does internal/session/turn_factory.go wire steps?",
		ThinkState:  "golang",
		HasChatRole: true,
		Models:      models,
		Now:         now,
	})
	if withPath.Intention != router.IntentionSimpleChat {
		t.Errorf("expected path-referencing prompt to route to simple_chat, got %+v", withPath)
	}

	// 4. Warm-cache hysteresis: brief follow-up 45s after a medium turn stays on simple_chat
	warmFollowUp := det.Route(ctx, router.RouteRequest{
		Prompt:      "What about nil slices there?",
		ThinkState:  "golang",
		HasChatRole: true,
		Models:      models,
		Now:         now,
		LastTurn: &router.WarmPrefixHint{
			Intention:       router.IntentionSimpleChat,
			Role:            "chat",
			Model:           "gemini-4-neon",
			ContextStrategy: "medium",
			CompletedAt:     now.Add(-45 * time.Second),
			CachedTokens:    4200,
		},
	})
	if warmFollowUp.Intention != router.IntentionSimpleChat || !warmFollowUp.CacheAffinityHit {
		t.Errorf("expected warm medium prefix to hold simple_chat with CacheAffinityHit=true, got %+v", warmFollowUp)
	}

	// 5. Expired cache (> 4m TTL): concise standalone question drops cleanly back to quick_exchange
	expiredFollowUp := det.Route(ctx, router.RouteRequest{
		Prompt:      "What does io.LimitReader return on EOF?",
		ThinkState:  "golang",
		HasChatRole: true,
		Models:      models,
		Now:         now,
		LastTurn: &router.WarmPrefixHint{
			Intention:       router.IntentionSimpleChat,
			Role:            "chat",
			Model:           "gemini-4-neon",
			ContextStrategy: "medium",
			CompletedAt:     now.Add(-10 * time.Minute),
		},
	})
	if expiredFollowUp.Intention != router.IntentionQuickExchange || expiredFollowUp.CacheAffinityHit {
		t.Errorf("expected expired prefix to allow quick_exchange with CacheAffinityHit=false, got %+v", expiredFollowUp)
	}
}

func TestDeterministicRouter_DirectArchitectEscalationIsOffByDefaultAndConservativeWhenOptedIn(t *testing.T) {
	ctx := context.Background()
	models := sampleModelsConfig()
	imperativePrompt := "Refactor internal/session/chat_session.go and internal/session/turn_factory.go to extract router state into a dedicated helper with unit tests."

	// Default: AllowDirectArchitect == false -> stays on chat (simple_chat), letting chat escalate via tool if needed
	defaultRouter := router.NewDeterministicRouter()
	defaultDec := defaultRouter.Route(ctx, router.RouteRequest{
		Prompt:      imperativePrompt,
		ThinkState:  "golang",
		HasChatRole: true,
		Models:      models,
	})
	if defaultDec.Intention != router.IntentionSimpleChat || defaultDec.Role != "chat" {
		t.Fatalf("expected default DeterministicRouter NOT to jump straight to architect, got %+v", defaultDec)
	}

	// Opt-in: AllowDirectArchitect == true -> promotes imperative path-targeted mutation, but NOT questions!
	optInRouter := router.NewDeterministicRouter(router.DeterministicConfig{
		AllowDirectArchitect: true,
	})
	promoted := optInRouter.Route(ctx, router.RouteRequest{
		Prompt:      imperativePrompt,
		ThinkState:  "golang",
		HasChatRole: true,
		Models:      models,
	})
	if promoted.Intention != router.IntentionArchitect || promoted.Role != "manager" {
		t.Errorf("expected opt-in AllowDirectArchitect to promote imperative multi-path mutation to architect, got %+v", promoted)
	}

	questionWithRefactorKeyword := optInRouter.Route(ctx, router.RouteRequest{
		Prompt:      "How would we refactor internal/session/chat_session.go without breaking streaming?",
		ThinkState:  "golang",
		HasChatRole: true,
		Models:      models,
	})
	if questionWithRefactorKeyword.Intention == router.IntentionArchitect {
		t.Errorf("expected question containing 'refactor' + path NOT to jump to architect, got %+v", questionWithRefactorKeyword)
	}
}