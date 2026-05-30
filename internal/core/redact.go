package core

import (
	"net/url"
	"regexp"
	"strings"
)

// defaultSensitiveHeaders are header keys whose values are always stripped.
var defaultSensitiveHeaders = []string{
	"authorization",
	"proxy-authorization",
	"cookie",
	"set-cookie",
	"x-api-key",
	"x-auth-token",
	"x-amz-security-token",
	"api-key",
	"x-api-token",
	"authentication",
	"x-session-token",
	"x-csrf-token",
}

// sensitiveQueryParams are URL query-parameter keys (compared case-insensitively)
// whose values are masked by RedactURL.
var sensitiveQueryParams = map[string]bool{
	"token":        true,
	"api_key":      true,
	"apikey":       true,
	"access_token": true,
	"accesstoken":  true,
	"key":          true,
	"secret":       true,
	"password":     true,
	"passwd":       true,
	"pwd":          true,
	"sig":          true,
	"signature":    true,
	"auth":         true,
}

// defaultPatterns are regex patterns whose matches are always masked.
// All patterns are linear (no nested quantifiers over overlapping classes) so
// they are safe against catastrophic backtracking; Go's RE2 engine is linear
// regardless, but the patterns are kept clean as a defensive measure.
var defaultPatterns = []string{
	`(?i)Bearer\s+[A-Za-z0-9._\-]+`,      // bearer tokens
	`eyJ[A-Za-z0-9._\-]+`,                // JWTs
	`[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+`, // emails
	`AKIA[0-9A-Z]{16}`,                   // AWS access key IDs

	// GitHub personal/oauth/server/refresh tokens
	`gh[pousr]_[A-Za-z0-9]{36,}`,
	// OpenAI API keys (incl. project-scoped sk-proj-)
	`sk-(?:proj-)?[A-Za-z0-9_\-]{20,}`,
	// Stripe secret / restricted keys
	`(?:sk|rk)_(?:live|test)_[A-Za-z0-9]{16,}`,
	// Slack tokens
	`xox[baprs]-[A-Za-z0-9\-]{10,}`,
	// Google API keys
	`AIza[0-9A-Za-z\-_]{35}`,
	// Google OAuth access tokens
	`ya29\.[0-9A-Za-z\-_]+`,
	// PEM private key blocks
	`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`,
	// DB connection strings carrying user:password@ credentials
	`(?:postgres|postgresql|mysql|mongodb(?:\+srv)?|redis|amqp)://[^:@/\s]+:[^@/\s]+@`,
}

// Redactor masks sensitive data in failures before storage or LLM send.
type Redactor struct {
	headers  map[string]bool
	patterns []*regexp.Regexp
}

// NewRedactor builds a Redactor from extra header keys and regex patterns.
// The supplied values are appended to the built-in defaults.
func NewRedactor(extraHeaders, extraPatterns []string) (*Redactor, error) {
	headers := map[string]bool{}
	for _, h := range defaultSensitiveHeaders {
		headers[strings.ToLower(h)] = true
	}
	for _, h := range extraHeaders {
		headers[strings.ToLower(h)] = true
	}

	patterns := make([]*regexp.Regexp, 0, len(defaultPatterns)+len(extraPatterns))
	for _, p := range append(append([]string{}, defaultPatterns...), extraPatterns...) {
		re, err := regexp.Compile(p)
		if err != nil {
			return nil, err
		}
		patterns = append(patterns, re)
	}

	return &Redactor{headers: headers, patterns: patterns}, nil
}

// RedactString masks all configured patterns in a string.
func (r *Redactor) RedactString(s string) string {
	for _, re := range r.patterns {
		s = re.ReplaceAllString(s, "[REDACTED]")
	}
	return s
}

// RedactURL masks credentials in a URL or path. It blanks any userinfo
// (user:pass@), masks the values of sensitive query parameters, and then runs
// the pattern redactor over the whole result as a fallback for tokens embedded
// in the path. If the input does not parse as a URL, it falls back to
// RedactString.
func (r *Redactor) RedactURL(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return r.RedactString(s)
	}

	// blank userinfo (user:pass@host -> host)
	if u.User != nil {
		u.User = nil
	}

	// mask sensitive query-parameter values
	if u.RawQuery != "" {
		q := u.Query()
		for key, vals := range q {
			if sensitiveQueryParams[strings.ToLower(key)] {
				for i := range vals {
					vals[i] = "[REDACTED]"
				}
				q[key] = vals
			}
		}
		u.RawQuery = q.Encode()
	}

	// fallback: run pattern redactor over the reassembled string to catch
	// tokens embedded in the path (e.g. /path/sk-proj-XXXX/more).
	return r.RedactString(u.String())
}

// RedactHeaders returns a copy with sensitive header values masked. Headers on
// the denylist are replaced entirely; retained headers have their values run
// through the pattern redactor so embedded tokens are still masked.
func (r *Redactor) RedactHeaders(h map[string]string) map[string]string {
	if h == nil {
		return nil
	}
	out := make(map[string]string, len(h))
	for k, v := range h {
		if r.headers[strings.ToLower(k)] {
			out[k] = "[REDACTED]"
			continue
		}
		out[k] = r.RedactString(v)
	}
	return out
}

// RedactFailure returns a deep copy of f with all sensitive data removed.
// Must be called before any prompt building, LLM send, or disk write.
func (r *Redactor) RedactFailure(f *Failure) *Failure {
	if f == nil {
		return nil
	}
	out := *f

	req := f.Request
	req.Headers = r.RedactHeaders(req.Headers)
	req.Body = r.RedactString(req.Body)
	req.URL = r.RedactURL(req.URL)
	out.Request = req

	resp := f.Response
	resp.Headers = r.RedactHeaders(resp.Headers)
	resp.Body = r.RedactString(resp.Body)
	out.Response = resp

	info := f.Error
	info.Message = r.RedactString(info.Message)
	info.Stack = r.RedactString(info.Stack)
	out.Error = info

	return &out
}
