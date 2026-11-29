// Package lzss is the game's DFS block codec (decompressor FUN @0x2de398, see
// docs/pom_notes.md): 4096-byte ring, init 0 with r=0xFEE, control byte LSB-first
// (bit=1 literal, bit=0 match), match = 2 bytes off=b1|((b2&0xf0)<<4) len=(b2&0xf)+3.
//
// DFS block: "DFS\x01" | u32 runtimeSize | u32 blockSize | LZSS stream@0x0C.
// On-disk the block is padded to align(blockSize,0x800); the game reads blockSize.
//
// Since a match token costs a constant 17 bits regardless of length, the optimal
// parse is an exact DP: cost[i]=min(9+cost[i+1], 17+cost[i+maxlen[i]]). Compress uses
// it (beats the game's own ratio).
package lzss

import "encoding/binary"

const ringN = 4096
const preZeros = ringN - 18 // 4078: init-zero ring region (N-F), r starts here

// Decompress expands a DFS block (header included).
func Decompress(block []byte) []byte {
	if len(block) < 0x0C {
		return nil
	}
	rt := int(binary.LittleEndian.Uint32(block[4:]))
	bs := int(binary.LittleEndian.Uint32(block[8:]))
	if bs > len(block) {
		bs = len(block)
	}
	ring := make([]byte, ringN)
	r := preZeros
	out := make([]byte, 0, rt)
	p := 0x0C
	for p < bs && len(out) < rt {
		flags := block[p]
		p++
		for bit := 0; bit < 8; bit++ {
			if p >= bs || len(out) >= rt {
				break
			}
			if flags&(1<<uint(bit)) != 0 {
				b := block[p]
				p++
				out = append(out, b)
				ring[r] = b
				r = (r + 1) & (ringN - 1)
			} else {
				if p+1 >= bs {
					break
				}
				b1, b2 := block[p], block[p+1]
				p += 2
				off := int(b1) | (int(b2&0xF0) << 4)
				n := int(b2&0x0F) + 3
				for k := 0; k < n; k++ {
					b := ring[off&(ringN-1)]
					off++
					out = append(out, b)
					ring[r] = b
					r = (r + 1) & (ringN - 1)
				}
			}
		}
	}
	return out
}

// Compress returns the LZSS stream (block bytes from 0x0C onward).
func Compress(data []byte) []byte {
	W := make([]byte, preZeros+len(data))
	copy(W[preZeros:], data)
	n := len(W)
	const hb = 1 << 16
	head := make([]int, hb)
	for i := range head {
		head[i] = -1
	}
	prev := make([]int, n)
	h3 := func(p int) int {
		if p+2 >= n {
			return 0
		}
		return (int(W[p])<<8 ^ int(W[p+1])<<4 ^ int(W[p+2])) & (hb - 1)
	}
	mlen := make([]int, n)
	mpos := make([]int, n)
	for i := preZeros; i < n; i++ {
		maxLen := 18
		if n-i < maxLen {
			maxLen = n - i
		}
		bl, bj := 0, -1
		if maxLen >= 3 {
			c := head[h3(i)]
			for t := 0; c >= 0 && i-c <= ringN && t < 8192; t++ {
				if W[c+bl] == W[i+bl] { // quick reject on current best
					L := 0
					for L < maxLen && W[c+L] == W[i+L] {
						L++
					}
					if L > bl {
						bl, bj = L, c
						if L >= maxLen {
							break
						}
					}
				}
				c = prev[c]
			}
		}
		mlen[i], mpos[i] = bl, bj
		if i+2 < n {
			k := h3(i)
			prev[i] = head[k]
			head[k] = i
		}
	}
	cost := make([]int, n+1)
	useMatch := make([]bool, n+1)
	for i := n - 1; i >= preZeros; i-- {
		best := 9 + cost[i+1] // literal: 8 data bits + 1 flag bit
		um := false
		if mlen[i] >= 3 {
			m := 17 + cost[i+mlen[i]] // match: 16 data bits + 1 flag bit (const cost)
			if m < best {
				best, um = m, true
			}
		}
		cost[i], useMatch[i] = best, um
	}
	out := []byte{}
	var flagPos int
	flagBit := 0
	emit := func(isLit bool) {
		if flagBit == 0 {
			out = append(out, 0)
			flagPos = len(out) - 1
		}
		if isLit {
			out[flagPos] |= 1 << uint(flagBit)
		}
		flagBit = (flagBit + 1) & 7
	}
	for i := preZeros; i < n; {
		if useMatch[i] {
			L := mlen[i]
			o := mpos[i] & (ringN - 1)
			emit(false)
			out = append(out, byte(o&0xff), byte(((o>>4)&0xf0)|(L-3)))
			i += L
		} else {
			emit(true)
			out = append(out, W[i])
			i++
		}
	}
	return out
}

// Pack builds a full DFS block (with header) from a raw asset.
func Pack(data []byte) []byte {
	s := Compress(data)
	blk := make([]byte, 0x0C+len(s))
	copy(blk, []byte{'D', 'F', 'S', 1})
	binary.LittleEndian.PutUint32(blk[4:], uint32(len(data)))
	binary.LittleEndian.PutUint32(blk[8:], uint32(len(blk)))
	copy(blk[0x0C:], s)
	return blk
}
