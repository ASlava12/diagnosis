// Package saferegex provides bounded, CPU-safe regular expression matching
// for operator-supplied patterns used in diagnostic filters.
package saferegex

import (
	"errors"
	"regexp"
	"strings"
	"sync"
)

const (
	maxPatternLen = 128
	maxInputLen   = 4096
	cacheSize     = 128
)

var cache = struct {
	mu    sync.Mutex
	items map[string]*regexp.Regexp
	order []string
}{items: map[string]*regexp.Regexp{}}

// Match applies a bounded regex pattern to a bounded input subject.
func Match(pattern, subject string) (bool, error) {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return false, nil
	}
	if len(pattern) > maxPatternLen {
		return false, errors.New("regex pattern is too long")
	}
	if len(subject) > maxInputLen {
		subject = subject[:maxInputLen]
	}

	re, err := compile(pattern)
	if err != nil {
		return false, err
	}
	return re.MatchString(subject), nil
}

func compile(pattern string) (*regexp.Regexp, error) {
	cache.mu.Lock()
	defer cache.mu.Unlock()

	if re, ok := cache.items[pattern]; ok {
		return re, nil
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	if len(cache.items) >= cacheSize {
		oldest := cache.order[0]
		cache.order = cache.order[1:]
		delete(cache.items, oldest)
	}
	cache.items[pattern] = re
	cache.order = append(cache.order, pattern)
	return re, nil
}
