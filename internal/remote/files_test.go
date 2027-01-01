package remote

import "testing"

func TestIsRoot(t *testing.T) {
	for _, p := range []string{"", ".", "/", "//", "./", "..", "../..", "/a/..", "a/../.."} {
		if !isRoot(p) {
			t.Errorf("%q should be refused", p)
		}
	}
	for _, p := range []string{"/a", "a", "/a/b/..", "a b"} {
		if isRoot(p) {
			t.Errorf("%q should be allowed", p)
		}
	}
}
