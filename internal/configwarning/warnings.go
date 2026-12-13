// Package configwarning summarizes sensitive values in user-saved configuration.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Warnings contain classifications and counts only; source text is never retained.
package configwarning

import (
	"sort"

	"termdeck/internal/privacy"
)

// SecretWarning identifies a sensitive-value category and its count in one field.
type SecretWarning struct {
	Field string `json:"field"`
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

// Summarize scans each named text field and returns deterministic type/count warnings.
func Summarize(fields map[string]string) []SecretWarning {
	scanner, err := privacy.New(privacy.Options{PII: true})
	if err != nil { // The fixed empty scanner options are valid; keep this boundary fail-safe.
		return nil
	}
	warnings := make([]SecretWarning, 0)
	for field, text := range fields {
		if text == "" {
			continue
		}
		counts := make(map[privacy.Kind]int)
		for _, hit := range scanner.Scan(text) {
			counts[hit.Kind]++
		}
		for kind, count := range counts {
			warnings = append(warnings, SecretWarning{Field: field, Kind: string(kind), Count: count})
		}
	}
	sort.Slice(warnings, func(i, j int) bool {
		if warnings[i].Field != warnings[j].Field {
			return warnings[i].Field < warnings[j].Field
		}
		return warnings[i].Kind < warnings[j].Kind
	})
	return warnings
}

// Detail packages warnings for audit records without ever including source values.
func Detail(warnings []SecretWarning) map[string]any {
	if warnings == nil {
		warnings = []SecretWarning{}
	}
	return map[string]any{"warnings": warnings}
}
