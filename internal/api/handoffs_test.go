package api

import "testing"

func TestUploadNeed(t *testing.T) {
	if got := uploadNeed(10 << 20); got != 10<<20+diskReserve {
		t.Errorf("known length: %d", got)
	}
	if got := uploadNeed(-1); got != diskReserve {
		t.Errorf("chunked: %d", got)
	}
}
