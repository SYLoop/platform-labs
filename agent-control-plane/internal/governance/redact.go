// Package governance is the MCP tool-call governance point: sensitive
// data redaction, allowlist enforcement, shadow-AI detection, risk
// classification and tool-result injection heuristics. It is pure (no
// I/O) so the policy test suite can pin its behaviour table by table.
package governance

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Detector is one pattern-based sensitive-data detector.
type Detector struct {
	Name string
	// Secret detectors raise a high-severity sensitive_data finding;
	// PII-style detectors (email, user paths) raise medium.
	Secret bool
	re     *regexp.Regexp
	// keep, when >0, keeps that capture group (e.g. the key name in
	// "password=...") and redacts the rest of the match.
	keep int
}

// Detectors in evaluation order (specific before generic).
var Detectors = []Detector{
	{Name: "private_key", Secret: true, re: regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)`)},
	{Name: "jwt", Secret: true, re: regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`)},
	{Name: "github_token", Secret: true, re: regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,})`)},
	{Name: "aws_access_key", Secret: true, re: regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{Name: "slack_token", Secret: true, re: regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`)},
	{Name: "acp_credential", Secret: true, re: regexp.MustCompile(`\bacp[kea]\.[0-9a-f-]{36}\.[0-9a-f-]{36}\.[0-9a-f]{64}\b`)},
	{Name: "bearer_token", Secret: true, re: regexp.MustCompile(`(?i)\b(bearer)\s+[A-Za-z0-9._~+/-]{16,}=*`), keep: 1},
	{Name: "secret_assignment", Secret: true, re: regexp.MustCompile(`(?i)\b((?:api[_-]?key|access[_-]?key|secret(?:[_-]?key)?|client[_-]?secret|token|passwd|password|pwd)\s*[:=]\s*)["']?[^\s"',;}]{6,}["']?`), keep: 1},
	{Name: "email", re: regexp.MustCompile(`\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b`)},
	{Name: "user_path", re: regexp.MustCompile(`(?:/home/|/Users/|[A-Za-z]:\\Users\\)[^\s"'/\\]+`)},
}

// sensitiveKeys: object keys whose value is redacted regardless of
// content (credentials passed as structured tool arguments).
var sensitiveKeys = map[string]bool{
	"password": true, "passwd": true, "secret": true, "token": true, "api_key": true, "apikey": true,
	"access_token": true, "refresh_token": true, "authorization": true, "client_secret": true,
	"private_key": true, "aws_secret_access_key": true, "cookie": true, "set-cookie": true,
}

// Redaction records one detector firing on one field.
type Redaction struct {
	Field    string `json:"field"`
	Detector string `json:"detector"`
	Count    int    `json:"count"`
	Secret   bool   `json:"secret"`
}

// Placeholder is what replaces a redacted span.
func Placeholder(detector string) string { return "[REDACTED:" + detector + "]" }

// RedactString applies every detector to s.
func RedactString(s, field string) (string, []Redaction) {
	var out []Redaction
	for _, d := range Detectors {
		n := 0
		s = d.re.ReplaceAllStringFunc(s, func(m string) string {
			n++
			if d.keep > 0 {
				sub := d.re.FindStringSubmatch(m)
				if len(sub) > d.keep {
					return sub[d.keep] + Placeholder(d.Name)
				}
			}
			return Placeholder(d.Name)
		})
		if n > 0 {
			out = append(out, Redaction{Field: field, Detector: d.Name, Count: n, Secret: d.Secret})
		}
	}
	return s, out
}

// RedactJSON walks a JSON document and redacts every string value (and
// every value under a sensitive key). Invalid JSON is treated as one
// string. root names the top-level field ("arguments", "result").
func RedactJSON(raw json.RawMessage, root string) (json.RawMessage, []Redaction) {
	if len(raw) == 0 {
		return raw, nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		s, red := RedactString(string(raw), "$."+root)
		b, _ := json.Marshal(s)
		return b, red
	}
	var reds []Redaction
	v = walk(v, "$."+root, &reds)
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`null`), reds
	}
	return b, mergeRedactions(reds)
}

func walk(v any, path string, reds *[]Redaction) any {
	switch x := v.(type) {
	case string:
		s, r := RedactString(x, path)
		*reds = append(*reds, r...)
		return s
	case map[string]any:
		for k, val := range x {
			p := path + "." + k
			if sensitiveKeys[strings.ToLower(k)] {
				if s, ok := val.(string); ok && strings.HasPrefix(s, "[REDACTED:") {
					continue
				}
				if val != nil && val != "" {
					x[k] = Placeholder("sensitive_key")
					*reds = append(*reds, Redaction{Field: p, Detector: "sensitive_key", Count: 1, Secret: true})
				}
				continue
			}
			x[k] = walk(val, p, reds)
		}
		return x
	case []any:
		for i, val := range x {
			x[i] = walk(val, path+"["+strconv.Itoa(i)+"]", reds)
		}
		return x
	default:
		return v
	}
}

func mergeRedactions(in []Redaction) []Redaction {
	if len(in) < 2 {
		return in
	}
	sort.SliceStable(in, func(i, j int) bool {
		if in[i].Field != in[j].Field {
			return in[i].Field < in[j].Field
		}
		return in[i].Detector < in[j].Detector
	})
	out := in[:1]
	for _, r := range in[1:] {
		last := &out[len(out)-1]
		if last.Field == r.Field && last.Detector == r.Detector {
			last.Count += r.Count
			continue
		}
		out = append(out, r)
	}
	return out
}
