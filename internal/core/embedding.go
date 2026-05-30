package core

import (
	"math"
	"sort"
)

// CosineSimilarity returns the cosine similarity of two equal-length vectors,
// in [-1, 1]. It returns 0 when the vectors differ in length or either is a
// zero vector (no meaningful direction), so callers can treat 0 as "no signal".
func CosineSimilarity(a, b []float64) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// ScoredCase pairs a case with its semantic similarity score.
type ScoredCase struct {
	Case  *Case
	Score float64
}

// RankCasesByEmbedding ranks cases that carry an embedding by cosine similarity
// to queryVec, descending, dropping any below minScore. Cases without an
// embedding are skipped (they can't be compared). This is tier-2 recall: it
// surfaces semantically-similar past fixes that share no fingerprint components
// with the current failure. Ties break by case ID for determinism.
func RankCasesByEmbedding(queryVec []float64, cases []*Case, minScore float64) []ScoredCase {
	if len(queryVec) == 0 {
		return nil
	}
	scored := make([]ScoredCase, 0, len(cases))
	for _, c := range cases {
		if c == nil || len(c.Embedding) == 0 {
			continue
		}
		s := CosineSimilarity(queryVec, c.Embedding)
		if s < minScore {
			continue
		}
		scored = append(scored, ScoredCase{Case: c, Score: s})
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].Score != scored[j].Score {
			return scored[i].Score > scored[j].Score
		}
		return scored[i].Case.ID < scored[j].Case.ID
	})
	return scored
}
