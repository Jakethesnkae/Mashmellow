package remote

import (
	"bytes"
	"testing"
)

func TestTelnetFilter(t *testing.T) {
	var out, reply bytes.Buffer
	f := &telnetFilter{out: &out, reply: &reply}
	in := []byte{'h', iac, will, optEcho, 'i', iac, do, 24, iac, sb, 24, 1, iac, se, iac, iac, '!'}
	for _, b := range in { // one byte at a time, as a slow network may deliver it
		f.Write([]byte{b})
	}
	if got := out.Bytes(); !bytes.Equal(got, []byte{'h', 'i', 255, '!'}) {
		t.Errorf("text: %v", got)
	}
	if got := reply.Bytes(); !bytes.Equal(got, []byte{iac, do, optEcho, iac, wont, 24}) {
		t.Errorf("replies: %v", got)
	}
}
