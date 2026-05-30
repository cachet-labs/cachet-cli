package llm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestEmbeddingAdapterInterface confirms both providers satisfy EmbeddingAdapter.
func TestEmbeddingAdapterInterface(t *testing.T) {
	var _ EmbeddingAdapter = NewOpenAIEmbeddingAdapter("k", "")
	var _ EmbeddingAdapter = NewOllamaEmbeddingAdapter("", "")
}

// TestOpenAIEmbeddingAdapterDefaults checks the default and explicit model.
func TestOpenAIEmbeddingAdapterDefaults(t *testing.T) {
	if a := NewOpenAIEmbeddingAdapter("k", ""); a.model != defaultOpenAIEmbed {
		t.Errorf("model = %q, want %q", a.model, defaultOpenAIEmbed)
	}
	if b := NewOpenAIEmbeddingAdapter("k", "text-embedding-3-large"); b.model != "text-embedding-3-large" {
		t.Errorf("explicit model not kept: %q", b.model)
	}
}

// TestOllamaEmbeddingAdapterDefaults checks the default URL/model and trimming.
func TestOllamaEmbeddingAdapterDefaults(t *testing.T) {
	a := NewOllamaEmbeddingAdapter("", "")
	if a.baseURL != defaultOllamaEndpoint {
		t.Errorf("baseURL = %q, want %q", a.baseURL, defaultOllamaEndpoint)
	}
	if a.model != defaultOllamaEmbed {
		t.Errorf("model = %q, want %q", a.model, defaultOllamaEmbed)
	}
	if b := NewOllamaEmbeddingAdapter("http://host:1/", "custom"); b.baseURL != "http://host:1" {
		t.Errorf("baseURL = %q, want trailing slash trimmed", b.baseURL)
	}
}

// TestOpenAIEmbedParsesVector drives the real Embed method against a stub server
// returning the documented {data:[{embedding:[...]}]} shape, and checks the
// Authorization header is sent.
func TestOpenAIEmbedParsesVector(t *testing.T) {
	want := []float64{0.1, -0.2, 0.3}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer k" {
			t.Errorf("auth header = %q, want Bearer k", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"embedding": want}},
		})
	}))
	defer srv.Close()

	a := NewOpenAIEmbeddingAdapter("k", "")
	a.endpoint = srv.URL
	a.client = srv.Client()

	got, err := a.Embed("hello")
	if err != nil {
		t.Fatalf("embed: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("vector len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("vector[%d] = %v, want %v", i, got[i], want[i])
		}
	}
}

// TestOpenAIEmbedErrorOnEmpty verifies an empty data array is an error.
func TestOpenAIEmbedErrorOnEmpty(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{}})
	}))
	defer srv.Close()
	a := NewOpenAIEmbeddingAdapter("k", "")
	a.endpoint = srv.URL
	a.client = srv.Client()
	if _, err := a.Embed("x"); err == nil {
		t.Error("expected error on empty data, got nil")
	}
}

// TestOpenAIEmbedErrorOnNon200 verifies a non-200 status is surfaced.
func TestOpenAIEmbedErrorOnNon200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"bad key"}`))
	}))
	defer srv.Close()
	a := NewOpenAIEmbeddingAdapter("k", "")
	a.endpoint = srv.URL
	a.client = srv.Client()
	if _, err := a.Embed("x"); err == nil {
		t.Error("expected error on 401, got nil")
	}
}

// TestOllamaEmbedParsesVector drives the real Ollama Embed against its
// {embedding:[...]} shape and confirms it hits /api/embeddings.
func TestOllamaEmbedParsesVector(t *testing.T) {
	want := []float64{1, 2, 3, 4}
	var hitPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitPath = r.URL.Path
		_ = json.NewEncoder(w).Encode(map[string]any{"embedding": want})
	}))
	defer srv.Close()

	a := NewOllamaEmbeddingAdapter(srv.URL, "")
	a.client = srv.Client()

	got, err := a.Embed("hello")
	if err != nil {
		t.Fatalf("embed: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("vector len = %d, want %d", len(got), len(want))
	}
	if hitPath != "/api/embeddings" {
		t.Errorf("hit path = %q, want /api/embeddings", hitPath)
	}
}
