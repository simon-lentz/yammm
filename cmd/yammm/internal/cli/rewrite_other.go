//go:build !unix

package cli

import (
	"errors"
	"io/fs"
	"os"
)

// descriptorInfo reports false: off Unix no path names a descriptor of the
// process ([hostpath.DescriptorNumber]).
func descriptorInfo(int) (fs.FileInfo, bool) { return nil, false }

// dupDescriptor is never called: off Unix no path names a descriptor of the
// process.
func dupDescriptor(int) (*os.File, error) { return nil, errors.ErrUnsupported }
