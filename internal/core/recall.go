package core

import (
	"sort"
	"strconv"
	"strings"
)

// Component weights used when scoring a candidate fingerprint against a query
// fingerprint. Route is the strongest signal, then error type, then method and
// status class. The maximum possible score (an exact match) is 7.
const (
	weightRoute       = 3 // same normalized route
	weightErrType     = 2 // same canonical error type
	weightMethod      = 1 // same HTTP method
	weightStatusClass = 1 // same status class (both 2xx/3xx/4xx/5xx)
)

// fingerprintParts splits a fingerprint into its four canonical components:
// METHOD, ROUTE, STATUS, ERRTYPE. The route CAN contain ':' (normalized routes
// use ":id" placeholders), so we anchor on the METHOD (first ':') and the
// trailing STATUS:ERRTYPE (last two ':'-separated fields), treating everything
// in between as the route. Missing fields come back empty, making scoring
// defensive against malformed input.
func fingerprintParts(fp string) (method, route, status, errType string) {
	first := strings.IndexByte(fp, ':')
	if first < 0 {
		return fp, "", "", ""
	}
	method = fp[:first]
	rest := fp[first+1:]

	// errType is after the last ':'; status is between the last two ':'.
	lastColon := strings.LastIndexByte(rest, ':')
	if lastColon < 0 {
		return method, rest, "", ""
	}
	errType = rest[lastColon+1:]
	beforeErr := rest[:lastColon]

	statusColon := strings.LastIndexByte(beforeErr, ':')
	if statusColon < 0 {
		return method, beforeErr, "", errType
	}
	route = beforeErr[:statusColon]
	status = beforeErr[statusColon+1:]
	return method, route, status, errType
}

// statusClass returns the leading digit of an HTTP status (status / 100), e.g.
// "404" -> 4. It returns 0 for unparseable or empty status strings.
func statusClass(status string) int {
	n, err := strconv.Atoi(strings.TrimSpace(status))
	if err != nil || n <= 0 {
		return 0
	}
	return n / 100
}

// ScoreFingerprint scores how relevant a candidate fingerprint is to a query
// fingerprint, summing component weights:
//
//	+3 same route
//	+2 same error type
//	+1 same method
//	+1 same status class (both 2xx / 3xx / 4xx / 5xx)
//
// An exact match scores 7; a totally unrelated candidate scores 0. The function
// is defensive: malformed fingerprints with fewer than four fields simply score
// the components they can match and never panic.
func ScoreFingerprint(query, candidate string) int {
	qMethod, qRoute, qStatus, qErr := fingerprintParts(query)
	cMethod, cRoute, cStatus, cErr := fingerprintParts(candidate)

	score := 0
	if qRoute != "" && qRoute == cRoute {
		score += weightRoute
	}
	if qErr != "" && qErr == cErr {
		score += weightErrType
	}
	if qMethod != "" && qMethod == cMethod {
		score += weightMethod
	}
	if qc := statusClass(qStatus); qc != 0 && qc == statusClass(cStatus) {
		score += weightStatusClass
	}
	return score
}

// RankCases sorts cases by descending relevance to queryFP and drops any case
// whose fingerprint scores 0 (i.e. nothing in common). Ties preserve input
// order (stable sort), so callers can pre-order by recency.
func RankCases(queryFP string, cases []*Case) []*Case {
	scored := make([]*Case, 0, len(cases))
	scores := make(map[*Case]int, len(cases))
	for _, c := range cases {
		if c == nil {
			continue
		}
		s := ScoreFingerprint(queryFP, c.Fingerprint)
		if s <= 0 {
			continue
		}
		scores[c] = s
		scored = append(scored, c)
	}
	sort.SliceStable(scored, func(i, j int) bool {
		return scores[scored[i]] > scores[scored[j]]
	})
	return scored
}
