package core

import "testing"

func TestCosineSimilarity(t *testing.T) {
	// identical direction -> 1
	if got := CosineSimilarity([]float64{1, 0}, []float64{2, 0}); got < 0.999 {
		t.Errorf("parallel vectors cosine = %v, want ~1", got)
	}
	// orthogonal -> 0
	if got := CosineSimilarity([]float64{1, 0}, []float64{0, 1}); got != 0 {
		t.Errorf("orthogonal cosine = %v, want 0", got)
	}
	// length mismatch / zero vector -> 0 (no signal)
	if got := CosineSimilarity([]float64{1, 2, 3}, []float64{1, 2}); got != 0 {
		t.Errorf("mismatched-length cosine = %v, want 0", got)
	}
	if got := CosineSimilarity([]float64{0, 0}, []float64{1, 1}); got != 0 {
		t.Errorf("zero-vector cosine = %v, want 0", got)
	}
}

func TestRankCasesByEmbedding(t *testing.T) {
	query := []float64{1, 0, 0}
	near := &Case{ID: "c_near", Embedding: []float64{0.9, 0.1, 0}}
	far := &Case{ID: "c_far", Embedding: []float64{0, 1, 0}} // orthogonal -> score 0, below threshold
	noVec := &Case{ID: "c_novec"}                            // no embedding -> skipped

	ranked := RankCasesByEmbedding(query, []*Case{far, near, noVec}, 0.5)
	if len(ranked) != 1 {
		t.Fatalf("ranked len = %d, want 1 (only the near, high-sim case)", len(ranked))
	}
	if ranked[0].Case.ID != "c_near" {
		t.Errorf("top case = %q, want c_near", ranked[0].Case.ID)
	}
	if ranked[0].Score <= 0.5 {
		t.Errorf("near score = %v, want > 0.5", ranked[0].Score)
	}
}

func TestRankCasesByEmbeddingEmptyQuery(t *testing.T) {
	if got := RankCasesByEmbedding(nil, []*Case{{ID: "c_1", Embedding: []float64{1}}}, 0); got != nil {
		t.Errorf("empty query should rank nothing, got %v", got)
	}
}

func TestEmbedTextStable(t *testing.T) {
	c := &Case{Fingerprint: "GET:/x:404:not_found", RootCause: "rc", Fix: "fx"}
	if c.EmbedText() == "" {
		t.Error("EmbedText should not be empty")
	}
	f := &Failure{Fingerprint: "GET:/x:404:not_found", Error: ErrorInfo{Type: "not_found", Message: "missing"}}
	if FailureEmbedText(f) == "" {
		t.Error("FailureEmbedText should not be empty")
	}
}
