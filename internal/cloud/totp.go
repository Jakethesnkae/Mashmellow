package cloud

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/binary"
	"fmt"
	"strings"
	"time"
)

// matchStep finds the 30-second step a code belongs to, one step of clock
// drift allowed, or 0 (RFC 6238).
func matchStep(secret []byte, code string, now time.Time) int64 {
	code = strings.ReplaceAll(code, " ", "")
	for d := int64(-1); d <= 1; d++ {
		step := now.Unix()/30 + d
		h := hmac.New(sha1.New, secret)
		binary.Write(h, binary.BigEndian, step)
		sum := h.Sum(nil)
		n := binary.BigEndian.Uint32(sum[sum[19]&15:]) & 0x7fffffff
		if subtle.ConstantTimeCompare([]byte(fmt.Sprintf("%06d", n%1e6)), []byte(code)) == 1 {
			return step
		}
	}
	return 0
}
