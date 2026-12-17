package lsp

import (
	"bytes"
	"errors"
	"io"
	"math"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFraming_RecvReadsTheHeaderByTheProtocolsRules(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name  string
		input string
		want  string
		err   error
	}{
		{"length alone", "Content-Length: 2\r\n\r\n{}", "{}", nil},
		{"a name in any case", "content-LENGTH:2\r\n\r\n{}", "{}", nil},
		{"an unknown field is ignored", "X-Trace: on\r\nContent-Length: 2\r\n\r\n{}", "{}", nil},
		{"a bare LF ends a line", "Content-Length: 2\n\n{}", "{}", nil},
		{"an empty body", "Content-Length: 0\r\n\r\n", "", nil},
		{"the end before a header", "", "", io.EOF},
		{"the end inside a header", "Content-Length: 2\r\n", "", io.ErrUnexpectedEOF},
		{"the end inside a body", "Content-Length: 4\r\n\r\n{}", "", io.ErrUnexpectedEOF},
		{"no length", "Content-Type: application/vscode-jsonrpc\r\n\r\n{}", "", errFraming},
		{"a length given twice", "Content-Length: 2\r\nContent-Length: 2\r\n\r\n{}", "", errFraming},
		{"a negative length", "Content-Length: -1\r\n\r\n{}", "", errFraming},
		{"a length past int32", "Content-Length: " + strconv.Itoa(math.MaxInt32+1) + "\r\n\r\n{}", "", errFraming},
		{"a length that is no number", "Content-Length: 2x\r\n\r\n{}", "", errFraming},
		{"a line that is no field", "Content-Length 2\r\n\r\n{}", "", errFraming},
		{"space before the colon", "Content-Length : 2\r\n\r\n{}", "", errFraming},
		{"a folded line", "Content-Length: 2\r\n X: y\r\n\r\n{}", "", errFraming},
		{"an empty name", ": 2\r\nContent-Length: 2\r\n\r\n{}", "", errFraming},
		{"a signed length", "Content-Length: +2\r\n\r\n{}", "", errFraming},
		{"a length with a space inside", "Content-Length: 1 2\r\n\r\n{}", "", errFraming},
		{"a Content-Type that is no media type", "Content-Type: not a media type;;\r\nContent-Length: 2\r\n\r\n{}", "", errFraming},
		{"a charset with no value", "Content-Type: application/vscode-jsonrpc; charset\r\nContent-Length: 2\r\n\r\n{}", "", errFraming},
		{"spaces and tabs around a value", "Content-Length: \t2 \r\n\r\n{}", "{}", nil},
		{"a header line over the bound", "X: " + strings.Repeat("a", maxHeaderLine) + "\r\nContent-Length: 2\r\n\r\n{}", "", errFraming},
		{"a header line at the bound", "X: " + strings.Repeat("a", maxHeaderLine-len("X: \r\n")) + "\r\nContent-Length: 2\r\n\r\n{}", "{}", nil},
		{"a header line one byte past the bound", "X: " + strings.Repeat("a", maxHeaderLine-len("X: \r\n")+1) + "\r\nContent-Length: 2\r\n\r\n{}", "", errFraming},
		{"the end inside a first header line", "Content-Le", "", io.ErrUnexpectedEOF},
		{"the end before a body", "Content-Length: 4\r\n\r\n", "", io.ErrUnexpectedEOF},
		{"a negative length before a valid one", "Content-Length: -1\r\nContent-Length: 2\r\n\r\n{}", "", errFraming},
		{"a Content-Type with no subtype", "Content-Type: utf-8\r\nContent-Length: 2\r\n\r\n{}", "", errFraming},
		{"a Content-Type that is one token", "Content-Type: text; charset=utf-8\r\nContent-Length: 2\r\n\r\n{}", "", errFraming},
		{"an empty Content-Type", "Content-Type:\r\nContent-Length: 2\r\n\r\n{}", "", errFraming},
		{"an empty Content-Type after a charset", "Content-Type: application/vscode-jsonrpc; charset=utf-16\r\nContent-Type: \r\nContent-Length: 2\r\n\r\n{}", "", errFraming},
		{"a valid Content-Type after an empty one", "Content-Type:\r\nContent-Type: application/json\r\nContent-Length: 2\r\n\r\n{}", "", errFraming},
		{"a Content-Type given twice", "Content-Type: application/vscode-jsonrpc\r\ncontent-type: application/vscode-jsonrpc\r\nContent-Length: 2\r\n\r\n{}", "", errFraming},
		{"a Content-Type with its subtype", "Content-Type: application/json\r\nContent-Length: 2\r\n\r\n{}", "{}", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := newFraming(strings.NewReader(tt.input), nopWriteCloser{io.Discard}).Recv()
			if !errors.Is(err, tt.err) || (tt.err == nil && err != nil) {
				t.Fatalf("Recv() error = %v, want %v", err, tt.err)
			}
			if tt.err == nil && string(got) != tt.want {
				t.Errorf("Recv() = %q, want %q", got, tt.want)
			}
		})
	}
}

// The slack is the reader's own buffer. The test is not parallel, so the process's allocation count is this
// read's.
func TestFraming_AStatedLengthAllocatesOnlyWhatArrives(t *testing.T) {
	const slack = 64 << 10
	input := "Content-Length: " + strconv.Itoa(math.MaxInt32) + "\r\n\r\n{}"
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := newFraming(strings.NewReader(input), nopWriteCloser{io.Discard}).Recv()
	runtime.ReadMemStats(&after)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("Recv() error = %v, want io.ErrUnexpectedEOF", err)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > bodyStep+slack {
		t.Errorf("a stated length of %d allocated %d bytes, want at most %d", math.MaxInt32, got, bodyStep+slack)
	}

	// One byte past bodyStep makes the buffer double once, so the read allocates about three times what
	// arrived. The bound leaves room for the race detector.
	sent := bodyStep + 1
	cut := strings.NewReader("Content-Length: " + strconv.Itoa(math.MaxInt32) + "\r\n\r\n" + strings.Repeat("x", sent))
	runtime.ReadMemStats(&before)
	_, err = newFraming(cut, nopWriteCloser{io.Discard}).Recv()
	runtime.ReadMemStats(&after)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("Recv() error = %v, want io.ErrUnexpectedEOF", err)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > uint64(8*sent) {
		t.Errorf("a stated length of %d with %d bytes sent allocated %d bytes, want at most eight times what arrived", math.MaxInt32, sent, got)
	}

	var grown bytes.Buffer
	grown.WriteString("Content-Length: " + strconv.Itoa(3*bodyStep) + "\r\n\r\n")
	body := bytes.Repeat([]byte("x"), 3*bodyStep)
	grown.Write(body)
	runtime.ReadMemStats(&before)
	got, err := newFraming(&grown, nopWriteCloser{io.Discard}).Recv()
	runtime.ReadMemStats(&after)
	if err != nil || !bytes.Equal(got, body) {
		t.Errorf("a body of %d bytes read as %d bytes, %v", len(body), len(got), err)
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > uint64(3*len(body)) {
		t.Errorf("a body of %d bytes allocated %d bytes, want at most three times its length", len(body), alloc)
	}
}

func TestFraming_RecvReadsUTF8UnderEveryContentTypeThatAllowsIt(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		header string
		utf8   bool
	}{
		{"application/vscode-jsonrpc; charset=utf-8", true},
		{"application/vscode-jsonrpc; charset=UTF8", true},
		{"application/vscode-jsonrpc", true},
		{`application/vscode-jsonrpc; charset="utf-8"`, true},
		{"application/vscode-jsonrpc; charset=latin1", false},
	} {
		input := "Content-Type: " + tt.header + "\r\nContent-Length: 2\r\n\r\n{}"
		got, err := newFraming(strings.NewReader(input), nopWriteCloser{io.Discard}).Recv()
		_, refused := errors.AsType[*charsetError](err)
		if refused == tt.utf8 || string(got) != "{}" {
			t.Errorf("Content-Type %q: Recv() = %q, %v; want the body, refused %t", tt.header, got, err, !tt.utf8)
		}
	}
}

func TestFraming_SendWritesOneMessage(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	if err := newFraming(strings.NewReader(""), nopWriteCloser{&out}).Send([]byte("{}")); err != nil {
		t.Fatal(err)
	}
	if want := "Content-Type: " + contentType + "\r\nContent-Length: 2\r\n\r\n{}"; out.String() != want {
		t.Errorf("Send wrote %q, want %q", out.String(), want)
	}
}

// readsDirect records how large a buffer each read was handed, which bufio passes straight through for a read
// larger than its own.
type readsDirect struct {
	r         io.Reader
	delivered int
	most      float64
}

func (d *readsDirect) Read(p []byte) (int, error) {
	if d.delivered >= bodyStep {
		d.most = max(d.most, float64(d.delivered+len(p))/float64(d.delivered))
	}
	n, err := d.r.Read(p)
	d.delivered += n
	return n, err
}

func TestFraming_TheBodyBufferHoldsAtMostTwiceWhatArrived(t *testing.T) {
	t.Parallel()
	sent := 5*bodyStep + 1
	header := "Content-Length: " + strconv.Itoa(math.MaxInt32) + "\r\n\r\n"
	in := &readsDirect{r: strings.NewReader(header + strings.Repeat("x", sent))}
	_, err := newFraming(in, nopWriteCloser{io.Discard}).Recv()
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.LessOrEqual(t, in.most, 2.0, "the buffer held this many times the bytes that arrived")
}
