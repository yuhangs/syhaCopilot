package agent

// TokenUsage tracks token counts for a single agent/orchestrator run.
type TokenUsage struct {
	PromptTokensEstimate     int
	CompletionTokensEstimate int
	PromptTokensActual       int // from LLM API, 0 means not available
	CompletionTokensActual   int // from LLM API, 0 means not available
}

// TotalEstimated returns the estimated total tokens for this run.
func (u *TokenUsage) TotalEstimated() int {
	return u.PromptTokensEstimate + u.CompletionTokensEstimate
}

// TotalActual returns the API-reported total, or 0 if unavailable.
func (u *TokenUsage) TotalActual() int {
	if u.PromptTokensActual > 0 || u.CompletionTokensActual > 0 {
		return u.PromptTokensActual + u.CompletionTokensActual
	}
	return 0
}

// BestTotal returns the API-reported total if available, otherwise the estimate.
func (u *TokenUsage) BestTotal() int {
	if actual := u.TotalActual(); actual > 0 {
		return actual
	}
	return u.TotalEstimated()
}
