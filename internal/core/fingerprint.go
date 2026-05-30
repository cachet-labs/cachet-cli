package core

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

var (
	uuidRe   = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	numRe    = regexp.MustCompile(`^\d+$`)
	hexRe    = regexp.MustCompile(`(?i)^[0-9a-f]+$`)
	digitRe  = regexp.MustCompile(`\d`)
	letterRe = regexp.MustCompile(`[A-Za-z]`)
)

// idMinLen is the length floor below which a segment is never treated as an ID
// (other than UUIDs / pure-numeric segments, which have their own rules).
const idMinLen = 16

// looksLikeID reports whether a path segment looks like an opaque identifier
// (hash, hex digest, ULID, or random token) rather than a human-readable slug.
//
// A segment collapses to :id only when it is long AND high-entropy:
//   - pure hex of at least idMinLen chars (e.g. md5/sha digests), OR
//   - at least idMinLen chars containing BOTH a digit AND a letter
//     (covers ULIDs, nanoids, and most random tokens).
//
// A long all-letter slug (e.g. "thisisaveryverylongcategoryname") has no digit
// and is not pure hex beyond a..f, so it is NOT collapsed.
func looksLikeID(seg string) bool {
	if len(seg) < idMinLen {
		return false
	}
	if hexRe.MatchString(seg) {
		return true
	}
	if digitRe.MatchString(seg) && letterRe.MatchString(seg) {
		return true
	}
	return false
}

// NormalizeRoute replaces dynamic path segments with :id placeholders.
// It strips the query string, any URL fragment, and a trailing slash
// (except for the root "/").
func NormalizeRoute(path string) string {
	// strip scheme+host when given a full URL (keep only the path component)
	if u, err := url.Parse(path); err == nil && u.Host != "" && u.Path != "" {
		path = u.Path
	}
	// strip query string
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path = path[:i]
	}
	// strip fragment
	if i := strings.IndexByte(path, '#'); i >= 0 {
		path = path[:i]
	}
	// strip a single trailing slash, but keep root "/"
	if len(path) > 1 && strings.HasSuffix(path, "/") {
		path = strings.TrimRight(path, "/")
		if path == "" {
			path = "/"
		}
	}

	segments := strings.Split(path, "/")
	for i, seg := range segments {
		if seg == "" {
			continue
		}
		if uuidRe.MatchString(seg) || numRe.MatchString(seg) || looksLikeID(seg) {
			segments[i] = ":id"
		}
	}
	return strings.Join(segments, "/")
}

// errorTypeAliases maps common error-type variants to a canonical token so
// that drift in how callers spell an error does not fragment memory.
var errorTypeAliases = map[string]string{
	"timeout":            "timeout",
	"etimedout":          "timeout",
	"read_timeout":       "timeout",
	"deadline_exceeded":  "timeout",
	"econnrefused":       "upstream",
	"connection_refused": "upstream",
	"upstream_error":     "upstream",
	"not_found":          "not_found",
	"404":                "not_found",
	"unauthorized":       "auth",
	"401":                "auth",
	"auth":               "auth",
	"forbidden":          "auth",
	"403":                "auth",
	"rate_limit":         "rate_limit",
	"429":                "rate_limit",
	"too_many_requests":  "rate_limit",
	"validation":         "validation",
	"invalid":            "validation",
	"bad_request":        "validation",
	"400":                "validation",
}

// NormalizeErrorType maps error-type variants to a canonical token. Unknown
// values are trimmed, lowercased, and have spaces replaced with underscores.
func NormalizeErrorType(errType string) string {
	t := strings.ToLower(strings.TrimSpace(errType))
	t = strings.ReplaceAll(t, " ", "_")
	if canon, ok := errorTypeAliases[t]; ok {
		return canon
	}
	return t
}

// Fingerprint builds the canonical failure fingerprint.
func Fingerprint(method, path string, status int, errType string) string {
	normRoute := NormalizeRoute(path)
	return fmt.Sprintf("%s:%s:%d:%s",
		strings.ToUpper(method),
		normRoute,
		status,
		NormalizeErrorType(errType),
	)
}
