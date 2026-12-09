package generator

import "fmt"

const (
	Max40Bits      = (uint64(1) << 40) - 1
	Max48Bits      = (uint64(1) << 48) - 1
	Max58Bits      = (uint64(1) << 58) - 1
	Mask24         = (uint64(1) << 24) - 1
	SlugPrefix     = "_"
	Base62Alphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
)

// Round keys for 24-bit half-mixing
var roundKeys = [4]uint64{
	0xA35B21,
	0xF4E19C,
	0x5C8A73,
	0x91D0E4,
}

// FeistelEncrypt ensures a strict 1-to-1 bijective mapping: Input != Input2 => Output != Output2
func FeistelEncrypt(input uint64) uint64 {
	input = input & Max48Bits

	left := (input >> 24) & Mask24
	right := input & Mask24

	for i := 0; i < 4; i++ {
		nextLeft := right

		// Non-linear round function F(right, key)
		x := (right ^ roundKeys[i]) & Mask24
		x = (x ^ (x >> 13)) * 0x5deece66d
		fOut := (x ^ (x >> 16)) & Mask24

		nextRight := (left ^ fOut) & Mask24
		left = nextLeft
		right = nextRight
	}

	return (left << 24) | right
}

// ToBase62 encodes an id in a fixed number of steps, with no retries.
// A 40-bit id becomes '_' + 7 base62 characters (8 total); 62^7 > 2^40, so the
// mapping is one-to-one. A 58-bit id becomes '_' + 10 base62 characters (11 total);
// 62^10 > 2^58, so those ids do not collide either.
func ToBase62(val uint64, bits int) (string, error) {
	switch bits {
	case 40:
		if val > Max40Bits {
			return "", fmt.Errorf("value %d does not fit in 40 bits", val)
		}
		return SlugPrefix + EncodeBase62(val, 7), nil
	case 58:
		if val > Max58Bits {
			return "", fmt.Errorf("value %d does not fit in 58 bits", val)
		}
		return SlugPrefix + EncodeBase62(val, 10), nil
	default:
		return "", fmt.Errorf("unsupported id width %d", bits)
	}
}

// EncodeBase62 writes val as a fixed-width base62 string.
func EncodeBase62(val uint64, width int) string {
	buf := make([]byte, width)
	for i := width - 1; i >= 0; i-- {
		buf[i] = Base62Alphabet[val%62]
		val /= 62
	}
	return string(buf)
}

// mixBits is a balanced Feistel permutation over an even bit width (1..64).
// An input below 2^bits maps to a different output in the same range.
func mixBits(input uint64, bits int) uint64 {
	half := uint(bits / 2)
	mask := uint64(1)<<half - 1
	if bits < 64 {
		input &= uint64(1)<<uint(bits) - 1
	}

	left := (input >> half) & mask
	right := input & mask
	for i := 0; i < 4; i++ {
		nextLeft := right
		x := (right ^ (roundKeys[i] & mask)) & mask
		x = (x ^ (x >> 13)) * 0x5deece66d
		fOut := (x ^ (x >> 16)) & mask
		nextRight := (left ^ fOut) & mask
		left = nextLeft
		right = nextRight
	}
	return (left << half) | right
}
