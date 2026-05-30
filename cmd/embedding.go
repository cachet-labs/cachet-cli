package cmd

import (
	"github.com/cachet-labs/cachet-cli/internal/llm"
	"github.com/cachet-labs/cachet-cli/pkg/config"
)

// selectEmbeddingAdapter returns an embedding adapter when one is configured,
// or nil when embeddings are off (tier-1 recall only). Mirrors selectAdapter.
func selectEmbeddingAdapter(cfg *config.Config) llm.EmbeddingAdapter {
	if cfg == nil || !cfg.Embeddings.Enabled() {
		return nil
	}
	switch cfg.Embeddings.Provider {
	case "openai":
		return llm.NewOpenAIEmbeddingAdapter(cfg.Embeddings.APIKey, cfg.Embeddings.Model)
	case "ollama":
		return llm.NewOllamaEmbeddingAdapter(cfg.Embeddings.URL, cfg.Embeddings.Model)
	}
	return nil
}
