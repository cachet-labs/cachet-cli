package core

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// BuildResolverPrompt is defined in formatter.go (it fences the untrusted failure
// data and keeps the strict OUTPUT FORMAT lines outside that fence). The parser
// below depends only on the response keys, not on the prompt's exact wording.

// ParseResolverResponse parses the strict-format LLM output into a Case.
// It is tolerant of leading/trailing whitespace and extra blank lines.
func ParseResolverResponse(response, fingerprint string) (*Case, error) {
	fields := map[string]string{}
	for _, line := range strings.Split(response, "\n") {
		idx := strings.IndexByte(line, ':')
		if idx < 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:idx]))
		val := strings.TrimSpace(line[idx+1:])
		if val != "" {
			fields[key] = val
		}
	}

	rootCause := fields["root cause"]
	if rootCause == "" {
		return nil, fmt.Errorf("resolver response is missing 'Root Cause'")
	}
	fix := fields["fix"]
	if fix == "" {
		return nil, fmt.Errorf("resolver response is missing 'Fix'")
	}

	category := strings.ToLower(fields["category"])
	if category == "" {
		category = "unknown"
	}

	// Confidence defaults to 0.0 when missing, unparseable, or out of range.
	// We deliberately do NOT clamp out-of-range values: a model that emits a
	// nonsense confidence (e.g. "5.0" or a missing field) is the least
	// trustworthy output, so it must score lowest — not be silently promoted to
	// 1.0. Treating those as 0.0 keeps the memory ranking honest.
	confidence := 0.0
	if raw := fields["confidence"]; raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v >= 0.0 && v <= 1.0 {
			confidence = v
		}
	}

	return &Case{
		ID:          "c_" + uuid.New().String(),
		Fingerprint: fingerprint,
		RootCause:   rootCause,
		Fix:         fix,
		Category:    category,
		Confidence:  confidence,
		CreatedAt:   time.Now().UTC(),
	}, nil
}
