// Exact caller-supplied secrets use a byte-oriented multi-pattern matcher.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：Never expose secret values in errors or diagnostics.
package privacy

import (
	"fmt"
	"strings"
)

const maxExactSecrets = 4096

type secretNode struct {
	next    map[byte]int
	fail    int
	depth   int
	lengths []int
}

type secretMatcher struct{ nodes []secretNode }

func newSecretMatcher(values []string) (*secretMatcher, error) {
	if len(values) > maxExactSecrets {
		return nil, fmt.Errorf("too many exact secrets")
	}
	m := &secretMatcher{nodes: []secretNode{{next: make(map[byte]int)}}}
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		state := 0
		for i := 0; i < len(value); i++ {
			b := value[i]
			next, ok := m.nodes[state].next[b]
			if !ok {
				next = len(m.nodes)
				m.nodes[state].next[b] = next
				m.nodes = append(m.nodes, secretNode{next: make(map[byte]int), depth: m.nodes[state].depth + 1})
			}
			state = next
		}
		m.nodes[state].lengths = append(m.nodes[state].lengths, len(value))
	}
	queue := make([]int, 0, len(m.nodes))
	for _, child := range m.nodes[0].next {
		queue = append(queue, child)
	}
	for head := 0; head < len(queue); head++ {
		state := queue[head]
		for b, child := range m.nodes[state].next {
			queue = append(queue, child)
			fail := m.nodes[state].fail
			for fail != 0 {
				if _, ok := m.nodes[fail].next[b]; ok {
					break
				}
				fail = m.nodes[fail].fail
			}
			if target, ok := m.nodes[fail].next[b]; ok && target != child {
				m.nodes[child].fail = target
			}
			m.nodes[child].lengths = append(m.nodes[child].lengths, m.nodes[m.nodes[child].fail].lengths...)
		}
	}
	return m, nil
}

func (s *Scanner) scanSecrets(text string) []Hit {
	if s == nil || s.secrets == nil || len(s.secrets.nodes) <= 1 {
		return nil
	}
	m := s.secrets
	state := 0
	hits := make([]Hit, 0)
	for i := 0; i < len(text); i++ {
		b := text[i]
		for state != 0 {
			if _, ok := m.nodes[state].next[b]; ok {
				break
			}
			state = m.nodes[state].fail
		}
		if next, ok := m.nodes[state].next[b]; ok {
			state = next
		}
		for _, n := range m.nodes[state].lengths {
			hits = append(hits, Hit{Kind: KindVaultSecret, Start: i + 1 - n, End: i + 1, Action: Mask})
		}
	}
	return hits
}

func (s *Scanner) unsettledSecretStart(text string) int {
	if s == nil || s.secrets == nil || len(s.secrets.nodes) <= 1 {
		return -1
	}
	m := s.secrets
	state := 0
	for i := 0; i < len(text); i++ {
		b := text[i]
		for state != 0 {
			if _, ok := m.nodes[state].next[b]; ok {
				break
			}
			state = m.nodes[state].fail
		}
		if next, ok := m.nodes[state].next[b]; ok {
			state = next
		}
	}
	if depth := m.nodes[state].depth; depth > 0 {
		return len(text) - depth
	}
	return -1
}
