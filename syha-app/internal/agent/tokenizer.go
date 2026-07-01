package agent

// EstimateTokens provides a heuristic token count for a text string.
//
// Most LLM tokenizers roughly follow these patterns:
//   - English text: ~4 characters per token
//   - Chinese/Japanese/Korean: ~1.5 characters per token (each CJK char ≈ 0.6–0.75 tokens)
//   - Code/JSON: ~3.5 characters per token
//
// This function classifies each character as ASCII or multi-byte and applies
// the appropriate ratio. It is a rough estimate — typically within ±20% of
// the true tokenizer count — and serves as a fallback when the LLM API does
// not return usage data.
func EstimateTokens(text string) int {
	if text == "" {
		return 0
	}
	asciiChars := 0
	multiByteChars := 0
	for _, r := range text {
		if r < 128 {
			asciiChars++
		} else {
			multiByteChars++
		}
	}
	// Estimate: ASCII ~4 chars/token, multi-byte ~1.5 chars/token
	est := float64(asciiChars)/4.0 + float64(multiByteChars)/1.5
	tokens := int(est + 0.5) // round
	if tokens < 1 {
		tokens = 1
	}
	return tokens
}
