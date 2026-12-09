package generator

import "testing"

func TestToBase62RoundTrip(t *testing.T) {
	sms := []uint64{0, 1, 62, 1<<39 - 1, 1 << 39, Max40Bits}
	for _, id := range sms {
		slug, err := ToBase62(id, 40)
		if err != nil {
			t.Fatal(err)
		}
		if len(slug) != 8 || slug[0] != '_' {
			t.Fatalf("40-bit slug %q len = %d", slug, len(slug))
		}
		got, ok := decode62(slug[1:])
		if !ok || got != id {
			t.Fatalf("40-bit %d encoded to %s decoded to %d ok=%v", id, slug, got, ok)
		}
	}

	rcs := []uint64{0, 1, 62, Max40Bits, 1 << 40, Max58Bits}
	for _, id := range rcs {
		slug, err := ToBase62(id, 58)
		if err != nil {
			t.Fatal(err)
		}
		if len(slug) != 11 || slug[0] != '_' {
			t.Fatalf("58-bit slug %q len = %d", slug, len(slug))
		}
		got, ok := decode62(slug[1:])
		if !ok || got != id {
			t.Fatalf("58-bit %d encoded to %s decoded to %d ok=%v", id, slug, got, ok)
		}
	}

	seen := map[string]uint64{}
	for id := uint64(0); id < 10000; id++ {
		slug, err := ToBase62(id, 40)
		if err != nil {
			t.Fatal(err)
		}
		if prev, ok := seen[slug]; ok {
			t.Fatalf("slug %s from %d and %d", slug, prev, id)
		}
		seen[slug] = id
	}
}

func decode62(s string) (uint64, bool) {
	var n uint64
	for i := 0; i < len(s); i++ {
		c := s[i]
		var d uint64
		switch {
		case c >= '0' && c <= '9':
			d = uint64(c - '0')
		case c >= 'a' && c <= 'z':
			d = uint64(c-'a') + 10
		case c >= 'A' && c <= 'Z':
			d = uint64(c-'A') + 36
		default:
			return 0, false
		}
		if n > (^uint64(0)-d)/62 {
			return 0, false
		}
		n = n*62 + d
	}
	return n, true
}
