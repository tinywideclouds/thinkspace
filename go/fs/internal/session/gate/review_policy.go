package gate

import (
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

// TokenThresholdPolicy is the default heuristic for context review.
type TokenThresholdPolicy struct{}

func NewTokenThresholdPolicy() *TokenThresholdPolicy {
	return &TokenThresholdPolicy{}
}

func (policy *TokenThresholdPolicy) ShouldReview(reviewPolicy thinkspace.ReviewPolicySettings, turnContext TurnContext) bool {
	if !reviewPolicy.Active {
		return false
	}

	estimatedTokens := policy.estimateTokens(turnContext, reviewPolicy.IncludePersona)
	return estimatedTokens >= reviewPolicy.MinTokens
}

func (policy *TokenThresholdPolicy) estimateTokens(turnContext TurnContext, includePersona bool) int {
	var totalCharacters int

	if includePersona {
		totalCharacters += len(turnContext.ManagerSystemPrompt)
	}

	for _, digest := range turnContext.LongTermMemory {
		totalCharacters += len(digest)
	}

	for _, history := range turnContext.RecentHistory {
		totalCharacters += len(history)
	}

	estimatedTextTokens := 0
	if totalCharacters > 0 {
		estimatedTextTokens = (totalCharacters + 3) / 4
	}

	fileTokens := 0
	for _, fileContext := range turnContext.FileContexts {
		fileTokens += fileContext.TokenCount
	}

	return estimatedTextTokens + fileTokens
}
