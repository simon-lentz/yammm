package snapshot

import (
	"errors"
	"io"
)

// limitReader caps the bytes read from r and tells a document over the cap from one that ends at it, which
// [io.LimitReader] cannot. readErr keeps the first error of r that is no truncation, since the JSON decoder
// drops one returned beside data.
type limitReader struct {
	r        io.Reader
	n        int64
	exceeded bool
	readErr  error
}

func newLimitReader(r io.Reader, n int64) *limitReader {
	return &limitReader{r: r, n: n}
}

func (lr *limitReader) Read(p []byte) (int, error) {
	if lr.exceeded {
		return 0, errHeaderLimitExceeded
	}
	if lr.n == 0 && len(p) > 0 {
		return lr.readPastLimit()
	}
	if int64(len(p)) > lr.n {
		p = p[:lr.n]
	}
	n, err := lr.read(p)
	lr.n -= int64(n)
	return n, err
}

// readPastLimit reads one byte that it never returns, to learn whether r ends at the limit.
func (lr *limitReader) readPastLimit() (int, error) {
	n, err := lr.read(make([]byte, 1))
	if n > 0 {
		lr.exceeded = true
		return 0, errHeaderLimitExceeded
	}
	return 0, err
}

func (lr *limitReader) read(p []byte) (int, error) {
	n, err := lr.r.Read(p)
	if err != nil && lr.readErr == nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		lr.readErr = err
	}
	return n, err //nolint:wrapcheck // io.Reader pass-through: callers depend on unwrapped io.EOF and io.ErrUnexpectedEOF sentinels.
}

var errHeaderLimitExceeded = errors.New("header size exceeded MaxHeaderSize")
