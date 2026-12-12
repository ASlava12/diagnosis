// Package limitjson bounds the size and nesting of operator-supplied JSON
// before it is decoded into Go values, so a deep or huge document cannot be
// used as a cheap memory/CPU denial-of-service vector.
package limitjson

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Validate checks that raw JSON is not deeper than maxDepth and does not
// contain more than maxValues scalar/structural values. maxDepth<=0 means
// use the safe default, maxValues<=0 means use the safe default.
func Validate(raw []byte, maxDepth, maxValues int) error {
	if maxDepth <= 0 {
		maxDepth = 30
	}
	if maxValues <= 0 {
		maxValues = 200000
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	depth := 0
	count := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			if err.Error() == "EOF" {
				return nil
			}
			return err
		}
		switch t := tok.(type) {
		case json.Delim:
			switch t {
			case '{', '[':
				depth++
				if depth > maxDepth {
					return fmt.Errorf("json nesting depth %d exceeds limit %d", depth, maxDepth)
				}
			case '}', ']':
				depth--
			}
			count++
		default:
			count++
		}
		if count > maxValues {
			return fmt.Errorf("json contains more than %d values", maxValues)
		}
	}
}
