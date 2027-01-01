package cloud

import (
	"testing"
	"time"
)

func TestOneTimeCodes(t *testing.T) {
	// RFC 6238 appendix B, last six digits
	secret := []byte("12345678901234567890")
	for at, code := range map[int64]string{59: "287082", 1111111109: "081804", 2000000000: "279037"} {
		if matchStep(secret, code, time.Unix(at, 0)) != at/30 {
			t.Errorf("code %s at %d was refused", code, at)
		}
	}
	if matchStep(secret, "287082", time.Unix(200, 0)) != 0 {
		t.Error("an old code was accepted")
	}
}
