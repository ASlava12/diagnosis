package limitjson

import (
	"strings"
	"testing"
)

func TestValidateAcceptsShallow(t *testing.T) {
	if err := Validate([]byte(`{"a":[1,2,{"b":3}]}`), 5, 100); err != nil {
		t.Fatalf("expected ok, got %v", err)
	}
}

func TestValidateRejectsDeep(t *testing.T) {
	deep := "[" + strings.Repeat("[", 100) + "]" + strings.Repeat("]", 100)
	if err := Validate([]byte(deep), 30, 1_000_000); err == nil {
		t.Fatal("expected depth rejection")
	}
}

func TestValidateRejectsTooManyValues(t *testing.T) {
	big := `[` + strings.Repeat(`1,`, 5000) + `1]`
	if err := Validate([]byte(big), 30, 100); err == nil {
		t.Fatal("expected value-count rejection")
	}
}
