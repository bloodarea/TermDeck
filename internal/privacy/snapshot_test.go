// Tests default snapshot validation, defensive copies, and concurrent publication.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：全局快照测试不可并行；断言失败不得输出规则或扫描原文。
package privacy

import (
	"reflect"
	"strings"
	"sync"
	"testing"
)

func preserveSnapshotRules(t *testing.T) {
	t.Helper()
	previous := Rules()
	t.Cleanup(func() {
		if err := SetCustomRules(previous); err != nil {
			t.Error("could not restore previous snapshot rules")
		}
	})
}

func TestSnapshotDefault(t *testing.T) {
	preserveSnapshotRules(t)
	if err := SetCustomRules(nil); err != nil {
		t.Fatal("empty rules were rejected")
	}
	scanner := Default()
	if scanner == nil || Default() != scanner {
		t.Fatal("default scanner was nil or not stable")
	}
	expected, err := New(Options{PII: true, PersonNames: true})
	if err != nil {
		t.Fatal("default scanner options were rejected")
	}
	text := "Email: sample@example.test; Name: Alice Example; " + fakeCredential("AKIA", 16)
	if !reflect.DeepEqual(scanner.Scan(text), expected.Scan(text)) {
		t.Fatal("default scanner did not use default detection options")
	}
}

func TestSnapshotInvalidLeavesPrevious(t *testing.T) {
	preserveSnapshotRules(t)
	rules := []Rule{{Name: "snapshot", Type: "word", Pattern: "snapshot-fixture", Enabled: true}}
	if err := SetCustomRules(rules); err != nil {
		t.Fatal("valid snapshot rules were rejected")
	}
	previous := Default()
	invalid := [][]Rule{
		{{Name: "snapshot", Type: "unknown", Pattern: "snapshot-fixture", Enabled: true}},
		{{Name: "snapshot", Type: "regex", Pattern: "[snapshot-fixture", Enabled: true}},
		{{Name: "snapshot", Type: "word", Pattern: "", Enabled: true}},
	}
	for i, candidate := range invalid {
		err := SetCustomRules(candidate)
		if err == nil {
			t.Fatalf("invalid rule case %d was accepted", i)
		}
		if candidate[0].Pattern != "" && strings.Contains(err.Error(), candidate[0].Pattern) {
			t.Fatalf("validation error case %d exposed raw rule text", i)
		}
		if Default() != previous || !reflect.DeepEqual(Rules(), rules) {
			t.Fatalf("invalid rule case %d replaced the previous snapshot", i)
		}
	}
}

func TestSnapshotRulesDefensiveCopies(t *testing.T) {
	preserveSnapshotRules(t)
	rules := []Rule{{Name: "snapshot", Kind: "custom", Type: "word", Pattern: "snapshot-fixture", Action: Warn, Enabled: true}}
	expected := append([]Rule(nil), rules...)
	if err := SetCustomRules(rules); err != nil {
		t.Fatal("valid snapshot rules were rejected")
	}
	scanner := Default()
	before := scanner.Scan(expected[0].Pattern)
	if len(before) == 0 {
		t.Fatal("published scanner did not detect its custom rule")
	}
	rules[0].Name = "changed-input"
	rules[0].Pattern = "changed-input-fixture"
	rules[0].Enabled = false
	if !reflect.DeepEqual(Rules(), expected) {
		t.Fatal("input mutation changed published rules")
	}
	returned := Rules()
	returned[0].Name = "changed-output"
	returned[0].Pattern = "changed-output-fixture"
	returned[0].Action = Allow
	if !reflect.DeepEqual(Rules(), expected) {
		t.Fatal("returned rule mutation changed published rules")
	}
	if !reflect.DeepEqual(scanner.Scan(expected[0].Pattern), before) {
		t.Fatal("rule slice mutation changed the published scanner")
	}
	if err := SetCustomRules(nil); err != nil || len(Rules()) != 0 || Default() == nil {
		t.Fatal("clearing rules did not preserve a usable default scanner")
	}
	if !reflect.DeepEqual(scanner.Scan(expected[0].Pattern), before) {
		t.Fatal("replacement changed a retained scanner")
	}
}

func TestSnapshotConcurrentSetAndScan(t *testing.T) {
	preserveSnapshotRules(t)
	if err := SetCustomRules(nil); err != nil {
		t.Fatal("empty rules were rejected")
	}
	retained := Default()
	text := "example " + fakeCredential("AKIA", 16)
	var workers sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		workers.Add(1)
		go func(writer bool) {
			defer workers.Done()
			for i := 0; i < 100; i++ {
				if writer {
					rules := []Rule{{Name: "snapshot", Type: "word", Pattern: "snapshot-fixture", Enabled: true}}
					if i%2 == 0 {
						rules = nil
					}
					if err := SetCustomRules(rules); err != nil {
						t.Error("concurrent snapshot publication failed")
						return
					}
					if len(rules) > 0 {
						rules[0].Pattern = "changed-input-fixture"
					}
					continue
				}
				scanner := Default()
				if scanner == nil || len(scanner.Scan(text)) == 0 || len(retained.Scan(text)) == 0 {
					t.Error("concurrent scan lost credential detection")
					return
				}
				current := Rules()
				if len(current) > 1 || len(current) == 1 && current[0].Pattern != "snapshot-fixture" {
					t.Error("concurrent read observed a mutated rule set")
					return
				}
				if len(current) > 0 {
					current[0].Pattern = "changed-output-fixture"
				}
			}
		}(worker%2 == 0)
	}
	workers.Wait()
}
