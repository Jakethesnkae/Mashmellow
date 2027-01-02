package mosh

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/subtle"
	"errors"
	"math/bits"
)

// ocb is AES-128-OCB, RFC 7253, as Mosh uses it: 16 byte tags, 12 byte nonces
// and nothing but the message. Go's library does not have it.
type ocb struct {
	b            cipher.Block
	star, dollar block
	l            [32]block
}

type block [aes.BlockSize]byte

func (a *block) xor(b block) { subtle.XORBytes(a[:], a[:], b[:]) }

func (a block) double() (out block) {
	for i := range 15 {
		out[i] = a[i]<<1 | a[i+1]>>7
	}
	out[15] = a[15]<<1 ^ 0x87*(a[0]>>7)
	return out
}

func newOCB(key []byte) (*ocb, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	o := &ocb{b: b}
	b.Encrypt(o.star[:], o.star[:])
	o.dollar = o.star.double()
	next := o.dollar
	for i := range o.l {
		next = next.double()
		o.l[i] = next
	}
	return o, nil
}

// start derives the first offset from the nonce.
func (o *ocb) start(nonce [12]byte) (out block) {
	var n block
	n[3] = 1
	copy(n[4:], nonce[:])
	low := n[15] & 63
	n[15] &^= 63
	var stretch [24]byte
	o.b.Encrypt(stretch[:16], n[:])
	subtle.XORBytes(stretch[16:], stretch[:8], stretch[1:9])
	skip, shift := low/8, low%8
	for i := range out {
		out[i] = stretch[int(skip)+i]<<shift | byte(uint16(stretch[int(skip)+i+1])>>(8-shift))
	}
	return out
}

func (o *ocb) run(nonce [12]byte, in []byte, crypt func(dst, src []byte), sealing bool) (out []byte, tag block) {
	offset, sum := o.start(nonce), block{}
	out = make([]byte, 0, len(in)+16)
	for i := uint(1); len(in) >= 16; i++ {
		offset.xor(o.l[bits.TrailingZeros(i)])
		x := block(in[:16])
		if sealing {
			sum.xor(x)
		}
		x.xor(offset)
		crypt(x[:], x[:])
		x.xor(offset)
		if !sealing {
			sum.xor(x)
		}
		out, in = append(out, x[:]...), in[16:]
	}
	if n := len(in); n > 0 {
		offset.xor(o.star)
		var pad, last block
		o.b.Encrypt(pad[:], offset[:])
		at := len(out)
		out = append(out, in...)
		subtle.XORBytes(out[at:], out[at:], pad[:n])
		if sealing {
			copy(last[:], in)
		} else {
			copy(last[:], out[at:])
		}
		last[n] = 0x80
		sum.xor(last)
	}
	sum.xor(offset)
	sum.xor(o.dollar)
	o.b.Encrypt(tag[:], sum[:])
	return out, tag
}

func (o *ocb) seal(nonce [12]byte, plain []byte) []byte {
	out, tag := o.run(nonce, plain, o.b.Encrypt, true)
	return append(out, tag[:]...)
}

func (o *ocb) open(nonce [12]byte, data []byte) ([]byte, error) {
	if len(data) < 16 {
		return nil, errors.New("too short")
	}
	end := len(data) - 16
	out, tag := o.run(nonce, data[:end], o.b.Decrypt, false)
	if subtle.ConstantTimeCompare(tag[:], data[end:]) != 1 {
		return nil, errors.New("not from this session")
	}
	return out, nil
}
