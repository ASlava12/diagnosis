// Package limitjson bounds the size and nesting of operator-supplied JSON
// before it is decoded into Go values, so a deep or huge document cannot be
// used as a cheap memory/CPU denial-of-service vector.
package limitjson

import (
	"bytes"
	"encoding/json/jsontext"
	"fmt"
	"io"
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
	dec := jsontext.NewDecoder(bytes.NewReader(raw))
	for count := 0; ; count++ {
		depth := dec.StackDepth()
		_, err := dec.ReadToken()
		if err == io.EOF && count > 0 {
			return nil
		}
		if err != nil {
			return err
		}
		if depth == 0 && count > 0 {
			return fmt.Errorf("multiple JSON values")
		}
		if dec.StackDepth() > maxDepth {
			return fmt.Errorf("json nesting exceeds limit %d", maxDepth)
		}
		if count >= maxValues {
			return fmt.Errorf("json contains more than %d values", maxValues)
		}
	}
}
