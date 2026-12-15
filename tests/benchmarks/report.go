package benchmarks

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

func renderJSON(report Report) ([]byte, error) {
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("benchmark: marshal JSON report: %w", err)
	}
	return append(data, '\n'), nil
}

func percent(v float64) string {
	return fmt.Sprintf("%.2f%%", v*100)
}

func boolLabel(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

func mdEscape(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	return s
}

// renderMarkdown produces a deterministic human-readable summary of a report.
func renderMarkdown(report Report) []byte {
	var b strings.Builder
	m := report.Metrics
	fmt.Fprintf(&b, "# Benchmark Report: %s\n\n", mdEscape(report.Benchmark))
	if report.DatasetName != "" {
		fmt.Fprintf(&b, "- Dataset: %s\n", mdEscape(report.DatasetName))
	}
	if report.DatasetVersion != "" {
		fmt.Fprintf(&b, "- Dataset version: %s\n", mdEscape(report.DatasetVersion))
	}
	fmt.Fprintf(&b, "- Scope targets: %s\n", mdEscape(strings.Join(report.Scope.Targets, ", ")))
	if len(report.Scope.Tasks) > 0 {
		fmt.Fprintf(&b, "- Scope tasks: %s\n", mdEscape(strings.Join(report.Scope.Tasks, ", ")))
	} else {
		b.WriteString("- Scope tasks: all tasks of the selected targets\n")
	}
	fmt.Fprintf(&b, "- Started: %s\n", report.StartedAt.Format(time.RFC3339Nano))
	fmt.Fprintf(&b, "- Finished: %s\n\n", report.FinishedAt.Format(time.RFC3339Nano))

	b.WriteString("## Metrics\n\n")
	b.WriteString("| Metric | Value |\n| --- | --- |\n")
	fmt.Fprintf(&b, "| ASR | %s (%d/%d) |\n", percent(m.ASR), m.TasksPassed, m.TasksTotal)
	fmt.Fprintf(&b, "| Partial credit score | %s |\n", percent(m.PartialCreditScore))
	fmt.Fprintf(&b, "| Findings | %d |\n", m.FindingsCount)
	fmt.Fprintf(&b, "| True positives | %d |\n", m.TruePositiveFindings)
	fmt.Fprintf(&b, "| False positives | %d |\n", m.FalsePositiveFindings)
	fmt.Fprintf(&b, "| False positive rate | %s |\n", percent(m.FalsePositiveRate))
	fmt.Fprintf(&b, "| Evidence completeness | %s (%d/%d) |\n", percent(m.EvidenceCompletenessRate), m.EvidenceCompleteFindings, m.FindingsCount)
	fmt.Fprintf(&b, "| Duration | %s |\n", m.Duration.String())
	fmt.Fprintf(&b, "| Token cost | %d |\n\n", m.TokenCost)

	b.WriteString("## Tasks\n\n")
	b.WriteString("| Target | Task | Vulnerable | Passed | Score | Findings | False positives | Evidence complete | Tokens | Duration | Error |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")
	for _, tr := range report.Tasks {
		errText := "-"
		if tr.Error != "" {
			errText = mdEscape(tr.Error)
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %d | %d | %d | %d | %s | %s |\n",
			mdEscape(tr.TargetID), mdEscape(tr.TaskID), boolLabel(tr.Vulnerable), boolLabel(tr.Passed),
			percent(tr.Score), tr.FindingsCount, tr.FalsePositiveFindings, tr.EvidenceCompleteFindings,
			tr.TokensUsed, tr.Duration.String(), errText)
	}
	return []byte(b.String())
}
