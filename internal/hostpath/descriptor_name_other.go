//go:build !linux && !darwin

package hostpath

// DescriptorName reports false: no other host yammm ships a binary for names a descriptor's file.
func DescriptorName(int) (string, bool) { return "", false }
