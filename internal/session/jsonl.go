package session

import (
	"bufio"
	"errors"
	"io"
)

// ForEachLine a JSONL-t soronként adja át, a sorvége karakterrel együtt, így a
// kapott szeletek összefűzése bájtra azonos az eredeti tartalommal. Az utolsó,
// sorvége nélküli sor is átadódik. A szelet csak a callback idejére érvényes.
//
// bufio.Scanner helyett Reader, mert egy sor (pl. nagy tool-eredmény) több MB is lehet.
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

// TrimEOL levágja a sor végéről a \n vagy \r\n karaktereket.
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
