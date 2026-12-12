package diag

import "testing"

func TestLimitedBufferCapsMemory(t *testing.T) {
	b := &limitedBuffer{limit: 10}
	n, err := b.Write([]byte("0123456789ABCDEF"))
	if err != nil {
		t.Fatalf("Write err: %v", err)
	}
	if n != 16 {
		t.Fatalf("expected Write to report 16 consumed, got %d", n)
	}
	if !b.exceeded() {
		t.Fatal("expected exceeded() true after overflow")
	}
	if got := string(b.Bytes()); got != "0123456789" {
		t.Fatalf("expected exactly limit bytes retained, got %q (%d bytes)", got, len(got))
	}
	// A second write must not grow the buffer further.
	_, _ = b.Write([]byte("more"))
	if len(b.Bytes()) != 10 {
		t.Fatalf("buffer grew past limit: %d bytes", len(b.Bytes()))
	}
}
