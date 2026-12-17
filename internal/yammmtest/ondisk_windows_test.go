//go:build windows

package yammmtest

import (
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

// shortPathName returns the 8.3 short form of the existing path long, or long
// itself where its volume generates no short names.
func shortPathName(t *testing.T, long string) string {
	t.Helper()
	p, err := syscall.UTF16PtrFromString(long)
	require.NoError(t, err)
	size, err := syscall.GetShortPathName(p, nil, 0)
	require.NoError(t, err, long)
	buf := make([]uint16, size)
	n, err := syscall.GetShortPathName(p, &buf[0], size)
	require.NoError(t, err, long)
	return syscall.UTF16ToString(buf[:n])
}
