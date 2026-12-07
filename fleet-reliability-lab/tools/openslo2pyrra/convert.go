// Package openslo2pyrra converts single-objective OpenSLO ratio documents
// into Pyrra ServiceLevelObjective objects. Pyrra v0.10.2 cannot read OpenSLO.
package openslo2pyrra

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

var canonical = regexp.MustCompile(`^sum\(rate\((.+)\[5m\]\)\)$`)

// SLO is a Pyrra object.
type SLO struct {
	APIVersion string   `yaml:"apiVersion"`
	Kind       string   `yaml:"kind"`
	Metadata   Metadata `yaml:"metadata"`
	Spec       Spec     `yaml:"spec"`
}

type Metadata struct {
	Name      string `yaml:"name"`
	Namespace string `yaml:"namespace"`
}

type Spec struct {
	Target      string    `yaml:"target"`
	Window      string    `yaml:"window"`
	Description string    `yaml:"description,omitempty"`
	Indicator   Indicator `yaml:"indicator"`
}

type Indicator struct {
	Ratio   *RatioIndicator   `yaml:"ratio,omitempty"`
	Latency *LatencyIndicator `yaml:"latency,omitempty"`
}

type RatioIndicator struct {
	Errors Metric `yaml:"errors"`
	Total  Metric `yaml:"total"`
}

type LatencyIndicator struct {
	Success Metric `yaml:"success"`
	Total   Metric `yaml:"total"`
}

type Metric struct {
	Metric string `yaml:"metric"`
}

// Convert turns one or more OpenSLO documents into Pyrra SLOs.
func Convert(in []byte) ([]SLO, error) {
	dec := yaml.NewDecoder(bytes.NewReader(in))
	var out []SLO
	for {
		var doc map[string]any
		err := dec.Decode(&doc)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if doc == nil {
			continue
		}
		kind, _ := doc["kind"].(string)
		if kind != "SLO" {
			continue
		}
		slo, err := convertOne(doc)
		if err != nil {
			return nil, err
		}
		out = append(out, slo)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no SLO documents")
	}
	return out, nil
}

func convertOne(doc map[string]any) (SLO, error) {
	meta, _ := doc["metadata"].(map[string]any)
	name, _ := meta["name"].(string)
	if name == "" {
		return SLO{}, fmt.Errorf("SLO is missing metadata.name")
	}
	spec, _ := doc["spec"].(map[string]any)
	if spec == nil {
		return SLO{}, fmt.Errorf("%s: missing spec", name)
	}
	if bm, _ := spec["budgetingMethod"].(string); bm != "Occurrences" {
		return SLO{}, fmt.Errorf("%s: budgetingMethod must be Occurrences", name)
	}
	window, err := oneWindow(spec["timeWindow"])
	if err != nil {
		return SLO{}, fmt.Errorf("%s: %w", name, err)
	}
	target, err := oneTarget(spec["objectives"])
	if err != nil {
		return SLO{}, fmt.Errorf("%s: %w", name, err)
	}
	ind, _ := spec["indicator"].(map[string]any)
	indSpec, _ := ind["spec"].(map[string]any)
	if _, ok := indSpec["thresholdMetric"]; ok {
		return SLO{}, fmt.Errorf("%s: thresholdMetric is refused", name)
	}
	ratio, _ := indSpec["ratioMetric"].(map[string]any)
	if ratio == nil {
		return SLO{}, fmt.Errorf("%s: only ratioMetric is accepted", name)
	}
	totalSel, err := selector(ratio["total"])
	if err != nil {
		return SLO{}, fmt.Errorf("%s total: %w", name, err)
	}
	desc, _ := spec["description"].(string)
	slo := SLO{
		APIVersion: "pyrra.dev/v1alpha1",
		Kind:       "ServiceLevelObjective",
		Metadata:   Metadata{Name: name, Namespace: "fleetlab"},
		Spec:       Spec{Target: formatTarget(target), Window: window, Description: desc},
	}
	if good, ok := ratio["good"]; ok {
		goodSel, err := selector(good)
		if err != nil {
			return SLO{}, fmt.Errorf("%s good: %w", name, err)
		}
		if strings.Contains(goodSel, `_bucket`) && strings.Contains(goodSel, `le="2"`) {
			slo.Spec.Indicator.Latency = &LatencyIndicator{
				Success: Metric{Metric: goodSel},
				Total:   Metric{Metric: bucketToCount(totalSel)},
			}
			return slo, nil
		}
	}
	var errorsSel string
	if bad, ok := ratio["bad"]; ok {
		errorsSel, err = selector(bad)
		if err != nil {
			return SLO{}, fmt.Errorf("%s bad: %w", name, err)
		}
	} else {
		goodSel, err := selector(ratio["good"])
		if err != nil {
			return SLO{}, fmt.Errorf("%s good: %w", name, err)
		}
		errorsSel, err = invertGood(goodSel)
		if err != nil {
			return SLO{}, fmt.Errorf("%s: %w", name, err)
		}
	}
	slo.Spec.Indicator.Ratio = &RatioIndicator{
		Errors: Metric{Metric: errorsSel},
		Total:  Metric{Metric: totalSel},
	}
	return slo, nil
}

func oneWindow(v any) (string, error) {
	list, ok := v.([]any)
	if !ok || len(list) != 1 {
		return "", fmt.Errorf("exactly one timeWindow is required")
	}
	w, _ := list[0].(map[string]any)
	dur, _ := w["duration"].(string)
	rolling, _ := w["isRolling"].(bool)
	if !rolling {
		return "", fmt.Errorf("timeWindow must be rolling")
	}
	if dur != "7d" && dur != "28d" {
		return "", fmt.Errorf("window %q is refused; only 7d and 28d are allowed", dur)
	}
	return dur, nil
}

func oneTarget(v any) (float64, error) {
	list, ok := v.([]any)
	if !ok || len(list) != 1 {
		return 0, fmt.Errorf("exactly one objective is required")
	}
	obj, _ := list[0].(map[string]any)
	switch t := obj["target"].(type) {
	case float64:
		return t, nil
	case int:
		return float64(t), nil
	default:
		return 0, fmt.Errorf("objective target is missing")
	}
}

func selector(v any) (string, error) {
	src, _ := v.(map[string]any)
	ms, _ := src["metricSource"].(map[string]any)
	if typ, _ := ms["type"].(string); typ != "Prometheus" {
		return "", fmt.Errorf("metric source must be Prometheus")
	}
	sp, _ := ms["spec"].(map[string]any)
	q, _ := sp["query"].(string)
	m := canonical.FindStringSubmatch(strings.TrimSpace(q))
	if m == nil {
		return "", fmt.Errorf("query %q is not canonical sum(rate(<selector>[5m]))", q)
	}
	return m[1], nil
}

func invertGood(selector string) (string, error) {
	if strings.Count(selector, "!~") != 1 {
		return "", fmt.Errorf("cannot invert %q; provide an explicit bad selector", selector)
	}
	return strings.Replace(selector, "!~", "=~", 1), nil
}

// bucketToCount is the Pyrra total for a histogram ratio.
// Pyrra v0.10.2 emits duplicate rules when total is the le="+Inf" bucket of the same histogram.
func bucketToCount(selector string) string {
	s := strings.Replace(selector, "_bucket", "_count", 1)
	s = strings.Replace(s, `,le="+Inf"`, "", 1)
	s = strings.Replace(s, `le="+Inf",`, "", 1)
	return s
}

func formatTarget(fraction float64) string {
	pct := math.Round(fraction*1000) / 10
	return strconv.FormatFloat(pct, 'f', -1, 64)
}
