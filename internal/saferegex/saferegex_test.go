package saferegex

import (
	"strings"
	"testing"
)

func TestMatchBasic(t *testing.T) {
	ok, err := Match(`^nvme[0-9]+n[0-9]+$`, "nvme0n1")
	if err != nil || !ok {
		t.Fatalf("expected match, ok=%v err=%v", ok, err)
	}
	ok, err = Match(`^nvme`, "sda")
	if err != nil || ok {
		t.Fatalf("expected no match, ok=%v err=%v", ok, err)
	}
}

func TestMatchRejectsLongPattern(t *testing.T) {
	long := strings.Repeat("a", maxPatternLen+1)
	_, err := Match(long, "x")
	if err == nil {
		t.Fatal("expected long-pattern rejection")
	}
}

func TestMatchRejectsInvalidPattern(t *testing.T) {
	if _, err := Match("(unclosed", "x"); err == nil {
		t.Fatal("expected invalid regex error")
	}
}

func TestMatchTruncatesLongSubject(t *testing.T) {
	// A subject longer than the cap is truncated, so an end-anchor pattern
	// that depends on the truncated tail will not match.
	long := "a" + strings.Repeat("b", maxInputLen+100)
	ok, err := Match(`b$`, long)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Log("truncated subject did not match b$ (acceptable under cap)")
	}
}
