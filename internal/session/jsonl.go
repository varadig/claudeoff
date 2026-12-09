package session

import (
	"bufio"
	"errors"
	"io"
)

// ForEachLine passes the JSONL line by line, including the line terminator, so
// concatenating the slices is byte-identical to the original content. The last line
// without a terminator is passed too. The slice is only valid during the callback.
//
// Reader instead of bufio.Scanner, because a single line (e.g. a large tool result) can be several MB.
func ForEachLine(r io.Reader, fn func(raw []byte) error) error {
	br := bufio.NewReaderSize(r, 64*1024)
	var long []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			long = append(long, chunk...)
			continue
		}
		line := chunk
		if long != nil {
			line = append(long, chunk...)
		}
		if len(line) > 0 {
			if ferr := fn(line); ferr != nil {
				return ferr
			}
		}
		long = nil
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// TrimEOL strips \n or \r\n from the end of a line.
func TrimEOL(raw []byte) []byte {
	n := len(raw)
	if n > 0 && raw[n-1] == '\n' {
		n--
		if n > 0 && raw[n-1] == '\r' {
			n--
		}
	}
	return raw[:n]
}
