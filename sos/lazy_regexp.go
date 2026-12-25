package sos

import (
	"regexp"
	"sync"
)

// lazyRegexp defers regexp.MustCompile until first use so package initialization
// stays near-zero cost for CLI startup, native .sos scripts, and unused English
// compiler subsystems. Every registered pattern is verified by
// TestAllLazyRegexpsCompile.
type lazyRegexp struct {
	pattern string
	once    sync.Once
	re      *regexp.Regexp
}

var (
	lazyRegexpRegistryMu sync.Mutex
	lazyRegexpRegistry   []*lazyRegexp
)

func mustCompileLazy(pattern string) *lazyRegexp {
	lr := &lazyRegexp{pattern: pattern}
	lazyRegexpRegistryMu.Lock()
	lazyRegexpRegistry = append(lazyRegexpRegistry, lr)
	lazyRegexpRegistryMu.Unlock()
	return lr
}

func (l *lazyRegexp) Regexp() *regexp.Regexp {
	l.once.Do(func() {
		l.re = regexp.MustCompile(l.pattern)
	})
	return l.re
}

func (l *lazyRegexp) String() string {
	return l.pattern
}

func (l *lazyRegexp) MatchString(s string) bool {
	return l.Regexp().MatchString(s)
}

func (l *lazyRegexp) Match(b []byte) bool {
	return l.Regexp().Match(b)
}

func (l *lazyRegexp) FindString(s string) string {
	return l.Regexp().FindString(s)
}

func (l *lazyRegexp) FindStringIndex(s string) []int {
	return l.Regexp().FindStringIndex(s)
}

func (l *lazyRegexp) FindStringSubmatch(s string) []string {
	return l.Regexp().FindStringSubmatch(s)
}

func (l *lazyRegexp) FindStringSubmatchIndex(s string) []int {
	return l.Regexp().FindStringSubmatchIndex(s)
}

func (l *lazyRegexp) FindAllString(s string, n int) []string {
	return l.Regexp().FindAllString(s, n)
}

func (l *lazyRegexp) FindAllStringIndex(s string, n int) [][]int {
	return l.Regexp().FindAllStringIndex(s, n)
}

func (l *lazyRegexp) FindAllStringSubmatch(s string, n int) [][]string {
	return l.Regexp().FindAllStringSubmatch(s, n)
}

func (l *lazyRegexp) FindAllStringSubmatchIndex(s string, n int) [][]int {
	return l.Regexp().FindAllStringSubmatchIndex(s, n)
}

func (l *lazyRegexp) ReplaceAllString(src, repl string) string {
	return l.Regexp().ReplaceAllString(src, repl)
}

func (l *lazyRegexp) ReplaceAllStringFunc(src string, repl func(string) string) string {
	return l.Regexp().ReplaceAllStringFunc(src, repl)
}

func (l *lazyRegexp) Split(s string, n int) []string {
	return l.Regexp().Split(s, n)
}

func (l *lazyRegexp) SubexpNames() []string {
	return l.Regexp().SubexpNames()
}

// dynamicRegexpCache memoizes small dynamically constructed regexes (such as
// column-name boundary patterns in schema_profile.go) with a bounded cap to
// prevent unbounded memory growth.
const maxDynamicRegexpCache = 512

var (
	dynamicRegexpMu    sync.RWMutex
	dynamicRegexpCache = make(map[string]*regexp.Regexp)
)

func cachedMustCompile(pattern string) *regexp.Regexp {
	dynamicRegexpMu.RLock()
	re, ok := dynamicRegexpCache[pattern]
	dynamicRegexpMu.RUnlock()
	if ok {
		return re
	}
	re = regexp.MustCompile(pattern)
	dynamicRegexpMu.Lock()
	if len(dynamicRegexpCache) >= maxDynamicRegexpCache {
		clear(dynamicRegexpCache)
	}
	dynamicRegexpCache[pattern] = re
	dynamicRegexpMu.Unlock()
	return re
}
