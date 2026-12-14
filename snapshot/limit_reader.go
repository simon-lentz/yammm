package snapshot

import (
	"errors"
	"io"
)

// limitReader caps the bytes read from r and tells a document over the cap from one that ends early, which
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
	if lr.n <= 0 {
		lr.exceeded = true
		return 0, errHeaderLimitExceeded
	}
	if int64(len(p)) > lr.n {
		p = p[:lr.n]
	}
	n, err := lr.r.Read(p)
	lr.n -= int64(n)
	if err != nil && lr.readErr == nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		lr.readErr = err
	}
	return n, err //nolint:wrapcheck // io.Reader pass-through: callers depend on unwrapped io.EOF and io.ErrUnexpectedEOF sentinels.
}

var errHeaderLimitExceeded = errors.New("header size exceeded MaxHeaderSize")
