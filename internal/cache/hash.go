package cache

// MinHashLength and MaxHashLength bound the length of a valid Nx cache hash.
const (
	MinHashLength = 8
	MaxHashLength = 128
)

// ValidHash reports whether s is a well-formed Nx cache hash: 8 to 128
// hexadecimal characters. Nx's numeric hashes are accepted, because digits
// are hexadecimal characters. A valid hash never contains a path separator,
// so it is safe to use as a file name on every platform.
func ValidHash(s string) bool {
	if len(s) < MinHashLength || len(s) > MaxHashLength {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case '0' <= c && c <= '9', 'a' <= c && c <= 'f', 'A' <= c && c <= 'F':
		default:
			return false
		}
	}
	return true
}
