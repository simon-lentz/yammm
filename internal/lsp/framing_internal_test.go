package lsp

import (
	"bytes"
	"io"
	"math"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

func TestFraming_Recv(t *testing.T) {
	t.Parallel()
	const length, body = "Content-Length: 2\r\n", "\r\n{}"
	line := func(size int) string { return "X: " + strings.Repeat("a", size-len("X: \r\n")) + "\r\n" }
	for input, want := range map[string]error{
		length + body:                            nil,
		"content-LENGTH:2\r\n" + body:            nil,
		"Content-Length: \t2 \r\n" + body:        nil,
		"X-Trace: on\r\n" + length + body:        nil,
		"Content-Length: 2\n\n{}":                nil,
		line(maxHeaderLine) + length + body:      nil,
		"":                                       io.EOF,
		"Content-Le":                             io.ErrUnexpectedEOF,
		length:                                   io.ErrUnexpectedEOF,
		"Content-Length: 4\r\n\r\n":              io.ErrUnexpectedEOF,
		"Content-Length: 4\r\n" + body:           io.ErrUnexpectedEOF,
		body:                                     errFraming,
		line(maxHeaderLine+1) + length + body:    errFraming,
		length + length + body:                   errFraming,
		"Content-Length: 0\r\n" + length + body:  errFraming,
		"Content-Length: -1\r\n" + length + body: errFraming,
		"Content-Length: -1\r\n" + body:          errFraming,
		"Content-Length: +2\r\n" + body:          errFraming,
		"Content-Length: 2x\r\n" + body:          errFraming,
		"Content-Length: 1 2\r\n" + body:         errFraming,
		"Content-Length: 2147483648\r\n" + body:  errFraming,
		"Content-Length:\r\n" + body:             errFraming,
		"Content-Length 2\r\n" + body:            errFraming,
		"Content-Length : 2\r\n" + body:          errFraming,
		length + " X: y\r\n" + body:              errFraming,
		": 2\r\n" + length + body:                errFraming,
		// A Content-Type is one media type of two parts.
		"Content-Type: application/json\r\n" + length + body:                                   nil,
		"Content-Type:application/vscode-jsonrpc;charset=UTF-8\r\n" + length + body:            nil,
		"Content-Type: application/vscode-jsonrpc; charset=utf8\r\n" + length + body:           nil,
		"content-type: application/vscode-jsonrpc; charset=\"utf-8\"\r\n" + length + body:      nil,
		"Content-Type:\r\n" + length + body:                                                    errFraming,
		"Content-Type: text; charset=utf-8\r\n" + length + body:                                errFraming,
		"Content-Type: not a media type;;\r\n" + length + body:                                 errFraming,
		"Content-Type: application/json; charset\r\n" + length + body:                          errFraming,
		"Content-Type: application/json\r\nContent-Type: application/json\r\n" + length + body: errFraming,
		"Content-Type:\r\nContent-Type: application/json\r\n" + length + body:                  errFraming,
	} {
		f := newFraming(strings.NewReader(input), nil)
		got, err := f.Recv()
		if want != nil {
			require.ErrorIs(t, err, want, "%.60q", input)
			continue
		}
		require.NoError(t, err, "%.60q", input)
		assert.Equal(t, "{}", string(got), "%.60q", input)
		_, err = f.Recv()
		require.ErrorIs(t, err, io.EOF, "%.60q", input)
	}

	// The body of another charset is returned, for the gate to answer.
	got, err := newFraming(strings.NewReader("Content-Type: application/json; charset=latin1\r\n"+length+body), nil).Recv()
	assert.Equal(t, &charsetError{header: "application/json; charset=latin1"}, err)
	assert.Equal(t, "{}", string(got))
	got, err = newFraming(strings.NewReader("Content-Length: 0\r\n\r\n"), nil).Recv()
	require.NoError(t, err)
	assert.Empty(t, got)
}

// reads records the largest buffer a read was handed, as a multiple of what arrived before it.
type reads struct {
	io.Reader
	arrived int
	most    float64
}

func (r *reads) Read(p []byte) (int, error) {
	if r.arrived >= bodyStep {
		r.most = max(r.most, float64(r.arrived+len(p))/float64(r.arrived))
	}
	n, err := r.Reader.Read(p)
	r.arrived += n
	return n, err
}

// The test is not parallel, so the process's allocations are this read's.
func TestFraming_ALengthStatedAndNotSentIsNotAllocated(t *testing.T) {
	const slack = 64 << 10 // the reader's own buffer
	header := "Content-Length: " + strconv.Itoa(math.MaxInt32) + "\r\n\r\n"
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := newFraming(strings.NewReader(header+"{}"), nil).Recv()
	runtime.ReadMemStats(&after)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.LessOrEqual(t, after.TotalAlloc-before.TotalAlloc, uint64(bodyStep+slack))

	in := &reads{Reader: strings.NewReader(header + strings.Repeat("x", 5*bodyStep+1))}
	_, err = newFraming(in, nil).Recv()
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.LessOrEqual(t, in.most, 2.0)

	body := strings.Repeat("0123456789", bodyStep/3)
	got, err := newFraming(strings.NewReader("Content-Length: "+strconv.Itoa(len(body))+"\r\n\r\n"+body), nil).Recv()
	require.NoError(t, err)
	assert.True(t, string(got) == body, "a body longer than its first buffer") //nolint:testifylint // a diff of 3 MiB
}

func TestFraming_Send(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	f := newFraming(nil, nopWriteCloser{&out})
	for range 2 {
		require.NoError(t, f.Send([]byte("{}")))
		assert.Equal(t, "Content-Type: application/vscode-jsonrpc; charset=utf-8\r\nContent-Length: 2\r\n\r\n{}", out.String())
		out.Reset()
	}
}
