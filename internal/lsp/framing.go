package lsp

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// contentType is the Content-Type the server writes on every message.
const contentType = "application/vscode-jsonrpc; charset=utf-8"

// maxHeaderLine bounds one header line, terminator included, so a peer that never
// ends a line cannot grow the read without limit.
const maxHeaderLine = 4096

// bodyStep is the body buffer a read starts with. Past it the buffer doubles as
// bytes arrive, so it holds at most twice what arrived, or bodyStep.
const bodyStep = 1 << 20

// errFraming is the class of every framing fault that ends the session: the
// stream holds no message boundary the server can trust after it.
var errFraming = errors.New("invalid message framing")

// charsetError reports a message whose Content-Type names an encoding other than
// UTF-8. The message is read whole, so the stream stays framed and the session
// goes on; the session gate answers a request it carries with an error.
type charsetError struct {
	header string
}

func (e *charsetError) Error() string {
	return fmt.Sprintf("content type %q: the server reads UTF-8 alone", e.header)
}

// framing is the protocol's base framing over r and w, with the header rules the
// package documentation's "# Transport" states. It replaces jrpc2's, which
// allocates twice a length the peer states and refuses every Content-Type but one
// spelling.
type framing struct {
	rd  *bufio.Reader
	wmu sync.Mutex
	w   io.WriteCloser
	buf bytes.Buffer
}

func newFraming(r io.Reader, w io.WriteCloser) *framing {
	return &framing{rd: bufio.NewReaderSize(r, maxHeaderLine), w: w}
}

// Recv returns the next message's body. It returns [io.EOF] when the input ends
// before a header starts, and [io.ErrUnexpectedEOF] when it ends inside one.
func (f *framing) Recv() ([]byte, error) {
	length, ctype, typed, err := f.readHeader()
	if err != nil {
		return nil, err
	}
	body, err := f.readBody(length)
	if err != nil {
		return nil, err
	}
	if !typed {
		return body, nil
	}
	utf8, err := readsUTF8(ctype)
	if err != nil {
		return nil, fmt.Errorf("%w: Content-Type %q: %w", errFraming, ctype, err)
	}
	if !utf8 {
		return body, &charsetError{header: ctype}
	}
	return body, nil
}

// readHeader returns the header's Content-Length and its Content-Type, with typed
// set when a Content-Type was given, empty or not.
func (f *framing) readHeader() (length int, ctype string, typed bool, err error) {
	length = -1
	for first := true; ; first = false {
		line, err := f.rd.ReadSlice('\n')
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			return 0, "", false, fmt.Errorf("%w: a header line is longer than %d bytes", errFraming, maxHeaderLine)
		case errors.Is(err, io.EOF) && first && len(line) == 0:
			return 0, "", false, io.EOF
		case errors.Is(err, io.EOF):
			return 0, "", false, io.ErrUnexpectedEOF
		case err != nil:
			return 0, "", false, err //nolint:wrapcheck // the input's own read error
		}
		text := strings.TrimRight(string(line), "\r\n")
		if text == "" {
			break
		}
		name, value, ok := strings.Cut(text, ":")
		if !ok || name == "" || strings.ContainsAny(name, " \t") {
			return 0, "", false, fmt.Errorf("%w: header line %q is no field", errFraming, text)
		}
		value = strings.Trim(value, " \t")
		switch strings.ToLower(name) {
		case "content-length":
			if length >= 0 {
				return 0, "", false, fmt.Errorf("%w: Content-Length is given twice", errFraming)
			}
			n, perr := strconv.ParseInt(value, 10, 32)
			if perr != nil || strings.Trim(value, "0123456789") != "" {
				return 0, "", false, fmt.Errorf("%w: Content-Length %q is not a length from 0 to %d", errFraming, value, math.MaxInt32)
			}
			length = int(n)
		case "content-type":
			if typed {
				return 0, "", false, fmt.Errorf("%w: Content-Type is given twice", errFraming)
			}
			ctype, typed = value, true
		}
	}
	if length < 0 {
		return 0, "", false, fmt.Errorf("%w: the header holds no Content-Length", errFraming)
	}
	return length, ctype, typed, nil
}

// readBody reads n bytes, growing its buffer as they arrive, so a length the
// peer states and does not send costs at most bodyStep.
func (f *framing) readBody(n int) ([]byte, error) {
	body := make([]byte, 0, min(n, bodyStep))
	for len(body) < n {
		if len(body) == cap(body) {
			body = slices.Grow(body, min(n-len(body), len(body)))
		}
		got, err := io.ReadFull(f.rd, body[len(body):min(n, cap(body))])
		body = body[:len(body)+got]
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
	}
	return body, nil
}

// readsUTF8 reports whether a Content-Type value lets the body be read as UTF-8,
// and an error for a value that is no media type, type/subtype (RFC 7231
// 3.1.1.1). [mime.ParseMediaType] alone takes a bare token, as a
// Content-Disposition holds.
func readsUTF8(value string) (bool, error) {
	mediaType, params, err := mime.ParseMediaType(value)
	if err != nil {
		return false, err //nolint:wrapcheck // Recv names the header around it
	}
	if !strings.Contains(mediaType, "/") {
		return false, fmt.Errorf("media type %q has no subtype", mediaType)
	}
	charset, ok := params["charset"]
	return !ok || strings.EqualFold(charset, "utf-8") || strings.EqualFold(charset, "utf8"), nil
}

// Send writes msg as one message. It is safe for concurrent use.
func (f *framing) Send(msg []byte) error {
	f.wmu.Lock()
	defer f.wmu.Unlock()
	f.buf.Reset()
	f.buf.WriteString("Content-Type: " + contentType + "\r\n")
	f.buf.WriteString("Content-Length: " + strconv.Itoa(len(msg)) + "\r\n\r\n")
	f.buf.Write(msg)
	_, err := f.w.Write(f.buf.Bytes())
	return err //nolint:wrapcheck // the output's own write error
}

// Close closes the output.
func (f *framing) Close() error {
	return f.w.Close() //nolint:wrapcheck // the output's own close error
}
