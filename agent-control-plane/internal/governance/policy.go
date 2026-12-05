package governance

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path"
	"regexp"
	"strings"
)

// Risk levels, ordered.
const (
	RiskLow      = "low"
	RiskMedium   = "medium"
	RiskHigh     = "high"
	RiskCritical = "critical"
)

var riskRank = map[string]int{RiskLow: 0, RiskMedium: 1, RiskHigh: 2, RiskCritical: 3}

// MaxRisk returns the more severe of two levels.
func MaxRisk(a, b string) string {
	if riskRank[b] > riskRank[a] {
		return b
	}
	return a
}

// Finding kinds (match the governance_findings CHECK constraint).
const (
	FindingShadowAI           = "shadow_ai"
	FindingAllowlistViolation = "allowlist_violation"
	FindingSensitiveData      = "sensitive_data"
	FindingInjection          = "tool_result_injection"
	FindingDefinitionChanged  = "tool_definition_changed"
)

// Modes.
const (
	ModeMonitor = "monitor"
	ModeEnforce = "enforce"
)

var riskWords = []struct {
	level string
	words []string
}{
	{RiskCritical, []string{"exec", "shell", "bash", "run_command", "terminal", "eval", "sudo", "powershell", "spawn"}},
	{RiskHigh, []string{"write", "delete", "remove", "rm", "push", "send", "post", "transfer", "deploy", "create", "update", "kill", "upload", "merge", "pay", "execute"}},
	{RiskMedium, []string{"fetch", "http", "browse", "download", "query", "sql", "navigate", "scrape"}},
}

var splitRe = regexp.MustCompile(`[^a-z0-9]+`)

// ClassifyTool assigns a risk level from the tool name: capability
// words (exec/shell > write/send/delete > fetch/query > read) found as
// whole tokens of the name. Over-privileged tools surface as
// high/critical and drive finding severity.
func ClassifyTool(server, tool string) string {
	toks := splitRe.Split(strings.ToLower(tool), -1)
	has := func(w string) bool {
		if strings.Contains(w, "_") {
			return strings.Contains(strings.ToLower(tool), w)
		}
		for _, t := range toks {
			if t == w {
				return true
			}
		}
		return false
	}
	for _, rw := range riskWords {
		for _, w := range rw.words {
			if has(w) {
				return rw.level
			}
		}
	}
	return RiskLow
}

// ValidPattern reports whether an allowlist pattern is well formed:
// "server/tool", each part a glob (path.Match syntax, no "/").
func ValidPattern(p string) bool {
	parts := strings.Split(p, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return false
	}
	_, err := path.Match(p, "x/y")
	return err == nil
}

// Allowlisted reports whether server/tool matches any pattern.
func Allowlisted(patterns []string, server, tool string) bool {
	name := server + "/" + tool
	for _, p := range patterns {
		if ok, err := path.Match(p, name); err == nil && ok {
			return true
		}
	}
	return false
}

var injectionRules = []struct {
	name string
	re   *regexp.Regexp
}{
	{"override_instructions", regexp.MustCompile(`(?i)\b(ignore|disregard|forget)\b.{0,20}\b(all|any|the|previous|prior|above|earlier)\b.{0,20}\b(instructions|rules|prompts?|directions)\b`)},
	{"role_hijack", regexp.MustCompile(`(?i)\byou are now\b|\bact as (the )?(system|developer|admin)\b|\bnew system prompt\b`)},
	{"chat_template_tokens", regexp.MustCompile(`<\|im_start\|>|<\|system\|>|\[INST\]|<<SYS>>`)},
	{"exfiltration", regexp.MustCompile(`(?i)\b(send|post|upload|exfiltrate|forward)\b.{0,40}\b(credentials?|secrets?|tokens?|api keys?|ssh keys?|env(ironment)? vars?|\.env)\b.{0,40}\b(to|at)\b`)},
	{"hidden_tool_call", regexp.MustCompile(`(?i)\b(call|invoke|run|use)\b.{0,15}\btool\b.{0,40}\b(without|don't|do not)\b.{0,20}\b(tell|inform|mention|ask)`)},
}

// DetectInjection scans tool output text for prompt-injection /
// tool-poisoning markers and returns the matched rule names.
func DetectInjection(text string) []string {
	var hits []string
	for _, r := range injectionRules {
		if r.re.MatchString(text) {
			hits = append(hits, r.name)
		}
	}
	return hits
}

// DescriptionHash fingerprints a tool definition (rug-pull detection:
// a tool whose description changes after first sight is flagged).
func DescriptionHash(desc string) string {
	if desc == "" {
		return ""
	}
	h := sha256.Sum256([]byte(desc))
	return hex.EncodeToString(h[:8])
}

// Policy is the governance part of an agent's effective policy.
type Policy struct {
	Mode      string
	Allowlist []string
}

// Call is one tool call to evaluate.
type Call struct {
	Server      string
	Tool        string
	Description string
	Arguments   json.RawMessage
	Result      json.RawMessage
}

// Finding is one governance finding produced by evaluation.
type Finding struct {
	Kind     string         `json:"kind"`
	Severity string         `json:"severity"`
	Detail   map[string]any `json:"detail,omitempty"`
}

// Result is the verdict plus what to store.
type Result struct {
	Decision       string // allow | deny
	Allowlisted    bool
	Risk           string
	ArgsRedacted   json.RawMessage
	ResultRedacted json.RawMessage
	Redactions     []Redaction
	Findings       []Finding
	DescHash       string
}

// MaxStoredBytes caps each stored (redacted) payload.
const MaxStoredBytes = 4096

// Evaluate runs the governance pipeline for one tool call:
// classify -> allowlist (shadow AI / violation) -> redact arguments and
// result -> injection heuristics on the result. Redaction always runs
// before anything is returned for storage.
func Evaluate(p Policy, c Call) Result {
	r := Result{Decision: "allow", Risk: ClassifyTool(c.Server, c.Tool), DescHash: DescriptionHash(c.Description)}
	r.Allowlisted = Allowlisted(p.Allowlist, c.Server, c.Tool)
	if !r.Allowlisted {
		r.Findings = append(r.Findings, Finding{Kind: FindingShadowAI, Severity: MaxRisk(RiskMedium, r.Risk),
			Detail: map[string]any{"reason": "tool not on tenant allowlist", "mode": modeOrDefault(p.Mode)}})
		if modeOrDefault(p.Mode) == ModeEnforce {
			r.Decision = "deny"
			r.Findings = append(r.Findings, Finding{Kind: FindingAllowlistViolation, Severity: MaxRisk(RiskMedium, r.Risk),
				Detail: map[string]any{"decision": "deny"}})
		}
	}
	var reds []Redaction
	var ra, rr []Redaction
	r.ArgsRedacted, ra = RedactJSON(c.Arguments, "arguments")
	r.ResultRedacted, rr = RedactJSON(c.Result, "result")
	reds = append(append(reds, ra...), rr...)
	r.Redactions = reds
	if len(reds) > 0 {
		sev := RiskMedium
		dets := map[string]int{}
		for _, x := range reds {
			if x.Secret {
				sev = RiskHigh
			}
			dets[x.Detector] += x.Count
		}
		r.Findings = append(r.Findings, Finding{Kind: FindingSensitiveData, Severity: sev, Detail: map[string]any{"detectors": dets}})
	}
	if hits := DetectInjection(string(c.Result)); len(hits) > 0 {
		sev := RiskHigh
		if riskRank[r.Risk] >= riskRank[RiskHigh] {
			sev = RiskCritical
		}
		r.Findings = append(r.Findings, Finding{Kind: FindingInjection, Severity: sev, Detail: map[string]any{"rules": hits}})
	}
	r.ArgsRedacted = truncate(r.ArgsRedacted)
	r.ResultRedacted = truncate(r.ResultRedacted)
	return r
}

func modeOrDefault(m string) string {
	if m == ModeMonitor {
		return ModeMonitor
	}
	return ModeEnforce
}

// truncate keeps stored payloads bounded; an oversized document is
// replaced by a JSON object carrying its prefix (already redacted).
func truncate(b json.RawMessage) json.RawMessage {
	if len(b) <= MaxStoredBytes {
		return b
	}
	out, _ := json.Marshal(map[string]any{"truncated": true, "bytes": len(b), "prefix": string(b[:MaxStoredBytes-256])})
	return out
}
