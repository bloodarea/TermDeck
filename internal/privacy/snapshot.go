// Publishes immutable default scanner and custom-rule snapshots.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：先完成默认初始化再发布；输入与返回规则不得共享可变切片。
package privacy

import (
	"sync"
	"sync/atomic"
)

type scannerSnapshot struct {
	scanner *Scanner
	rules   []Rule
}

var (
	defaultOnce     sync.Once
	defaultSnapshot atomic.Pointer[scannerSnapshot]
)

func initializeDefault() {
	defaultOnce.Do(func() {
		scanner, err := New(Options{PII: true, PersonNames: true})
		if err != nil {
			panic("privacy: invalid default scanner configuration")
		}
		defaultSnapshot.Store(&scannerSnapshot{scanner: scanner})
	})
}

// Default returns the current immutable scanner, initializing it on first use.
// Retained scanners remain valid after a later SetCustomRules call.
func Default() *Scanner {
	initializeDefault()
	return defaultSnapshot.Load().scanner
}

// SetCustomRules validates and publishes a replacement scanner and rule set.
// Invalid rules leave the previously published snapshot unchanged.
func SetCustomRules(rules []Rule) error {
	storedRules := copyRules(rules)
	scanner, err := New(Options{
		PII:         true,
		PersonNames: true,
		Custom:      copyRules(storedRules),
	})
	if err != nil {
		return err
	}
	initializeDefault()
	defaultSnapshot.Store(&scannerSnapshot{scanner: scanner, rules: storedRules})
	return nil
}

// Rules returns a defensive copy of the currently published custom rules.
func Rules() []Rule {
	initializeDefault()
	return copyRules(defaultSnapshot.Load().rules)
}

func copyRules(rules []Rule) []Rule {
	if rules == nil {
		return nil
	}
	cloned := make([]Rule, len(rules))
	copy(cloned, rules)
	return cloned
}
