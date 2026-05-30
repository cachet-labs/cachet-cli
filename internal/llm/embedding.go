package llm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// EmbeddingAdapter is the boundary for turning text into a vector embedding.
// Like Adapter, all provider SDK/HTTP details stay inside this package. A nil
// EmbeddingAdapter means embeddings are not configured (tier-2 recall is off).
type EmbeddingAdapter interface {
	// Embed returns the embedding vector for text.
	Embed(text string) ([]float64, error)
}

const (
	openAIEmbedEndpoint   = "https://api.openai.com/v1/embeddings"
	defaultOpenAIEmbed    = "text-embedding-3-small"
	defaultOllamaEmbed    = "nomic-embed-text"
	defaultOllamaEndpoint = "http://localhost:11434"
)

// OpenAIEmbeddingAdapter calls the OpenAI embeddings API over raw HTTP (no SDK).
type OpenAIEmbeddingAdapter struct {
	apiKey   string
	model    string
	endpoint string // overridable for tests; defaults to the public API
	client   *http.Client
}

// NewOpenAIEmbeddingAdapter creates an OpenAI embedding adapter. model defaults
// to text-embedding-3-small when empty.
func NewOpenAIEmbeddingAdapter(apiKey, model string) *OpenAIEmbeddingAdapter {
	if model == "" {
		model = defaultOpenAIEmbed
	}
	return &OpenAIEmbeddingAdapter{
		apiKey:   apiKey,
		model:    model,
		endpoint: openAIEmbedEndpoint,
		client:   &http.Client{Timeout: 30 * time.Second},
	}
}

// Embed returns the OpenAI embedding for text.
func (a *OpenAIEmbeddingAdapter) Embed(text string) ([]float64, error) {
	body, err := json.Marshal(map[string]any{
		"model": a.model,
		"input": text,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal embedding request: %w", err)
	}
	req, err := http.NewRequest(http.MethodPost, a.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build embedding request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.apiKey)

	resp, err := a.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("openai embedding request: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read embedding response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("openai embeddings returned %d: %s", resp.StatusCode, truncate(string(raw), 200))
	}

	var result struct {
		Data []struct {
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("parse embedding response: %w", err)
	}
	if len(result.Data) == 0 || len(result.Data[0].Embedding) == 0 {
		return nil, fmt.Errorf("openai embeddings returned no vector")
	}
	return result.Data[0].Embedding, nil
}

// OllamaEmbeddingAdapter calls a local Ollama server's embeddings endpoint. No
// data leaves the machine and there is no API cost.
type OllamaEmbeddingAdapter struct {
	baseURL string
	model   string
	client  *http.Client
}

// NewOllamaEmbeddingAdapter creates an Ollama embedding adapter. baseURL
// defaults to http://localhost:11434 and model to nomic-embed-text when empty.
func NewOllamaEmbeddingAdapter(baseURL, model string) *OllamaEmbeddingAdapter {
	if baseURL == "" {
		baseURL = defaultOllamaEndpoint
	}
	if model == "" {
		model = defaultOllamaEmbed
	}
	return &OllamaEmbeddingAdapter{
		baseURL: strings.TrimRight(baseURL, "/"),
		model:   model,
		client:  &http.Client{Timeout: 30 * time.Second},
	}
}

// Embed returns the Ollama embedding for text.
func (a *OllamaEmbeddingAdapter) Embed(text string) ([]float64, error) {
	body, err := json.Marshal(map[string]any{
		"model":  a.model,
		"prompt": text,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal embedding request: %w", err)
	}
	req, err := http.NewRequest(http.MethodPost, a.baseURL+"/api/embeddings", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build embedding request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := a.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ollama embedding request: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read embedding response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ollama embeddings returned %d: %s", resp.StatusCode, truncate(string(raw), 200))
	}

	// Ollama returns {"embedding":[...]} for /api/embeddings.
	var result struct {
		Embedding []float64 `json:"embedding"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("parse embedding response: %w", err)
	}
	if len(result.Embedding) == 0 {
		return nil, fmt.Errorf("ollama embeddings returned no vector")
	}
	return result.Embedding, nil
}
