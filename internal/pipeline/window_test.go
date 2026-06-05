package pipeline

import "testing"

func TestWindowOutputValidatePayload(t *testing.T) {
	if err := (windowOutput{op: wopCount}).validatePayload(); err != nil {
		t.Fatalf("wopCount without input should be valid: %v", err)
	}
	if err := (windowOutput{op: wopRank}).validatePayload(); err != nil {
		t.Fatalf("rank without input should be valid: %v", err)
	}
	if err := (windowOutput{op: wopSum}).validatePayload(); err == nil {
		t.Fatal("wopSum without input should be rejected")
	}
	if err := (windowOutput{op: wopNAcc}).validatePayload(); err == nil {
		t.Fatal("wopNAcc without accumulator payload should be rejected")
	}
}
