package validate

import (
	"bytes"
	"io"
	"os"
	"unicode/utf8"
)

// lineReader reads a file the way Python reads text files in universal
// newline mode: "\n", "\r\n" and a lone "\r" each end a line. It records
// which of them it saw, for validateData.py's line break check.
type lineReader struct {
	r                        io.Reader
	buf                      []byte
	start, end               int
	eof                      bool
	err                      error
	seenLF, seenCRLF, seenCR bool
}

func newLineReader(r io.Reader) *lineReader {
	return &lineReader{r: r, buf: make([]byte, 1<<20)}
}

// fill reads more data, growing the buffer when a line does not fit.
func (lr *lineReader) fill() {
	if lr.start > 0 {
		copy(lr.buf, lr.buf[lr.start:lr.end])
		lr.end -= lr.start
		lr.start = 0
	}
	if lr.end == len(lr.buf) {
		nb := make([]byte, 2*len(lr.buf))
		copy(nb, lr.buf[:lr.end])
		lr.buf = nb
	}
	n, err := lr.r.Read(lr.buf[lr.end:])
	lr.end += n
	if err == io.EOF {
		lr.eof = true
	} else if err != nil {
		lr.err = err
		lr.eof = true
	}
}

// next returns the next line without its line end, and whether it had
// one. The line is valid until the next call.
func (lr *lineReader) next() (line []byte, ended, ok bool) {
	for {
		seg := lr.buf[lr.start:lr.end]
		lf := bytes.IndexByte(seg, '\n')
		look := seg
		if lf >= 0 {
			look = seg[:lf]
		}
		if cr := bytes.IndexByte(look, '\r'); cr >= 0 {
			if cr+1 < len(seg) || lr.eof {
				line = seg[:cr]
				if cr+1 < len(seg) && seg[cr+1] == '\n' {
					lr.seenCRLF = true
					lr.start += cr + 2
				} else {
					lr.seenCR = true
					lr.start += cr + 1
				}
				return line, true, true
			}
		} else if lf >= 0 {
			lr.seenLF = true
			lr.start += lf + 1
			return seg[:lf], true, true
		} else if lr.eof {
			if len(seg) == 0 {
				return nil, false, false
			}
			lr.start = lr.end
			return seg, false, true
		}
		// The line goes on past the buffer, or a "\r" ends it and the next
		// byte decides whether it is a "\r\n".
		lr.fill()
	}
}

// newlines is Python's file.newlines as validateData.py prints it in its
// line break error: the representation without its first and last
// character, for a file with no line ends or with mixed ones.
func (lr *lineReader) newlines() (repr string, single bool) {
	var kinds []string
	if lr.seenCR {
		kinds = append(kinds, `'\r'`)
	}
	if lr.seenLF {
		kinds = append(kinds, `'\n'`)
	}
	if lr.seenCRLF {
		kinds = append(kinds, `'\r\n'`)
	}
	switch len(kinds) {
	case 0:
		return "on", false // repr(None)[1:-1]
	case 1:
		return "", true
	}
	s := kinds[0]
	for _, k := range kinds[1:] {
		s += ", " + k
	}
	return s, false
}

// validUTF8 reports whether a file is valid UTF-8 throughout, reading it
// in large blocks.
func validUTF8(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	buf := make([]byte, 4<<20)
	carry := 0
	for {
		n, err := f.Read(buf[carry:])
		n += carry
		eof := err == io.EOF
		if err != nil && !eof {
			return false, err
		}
		// Keep an incomplete character at the end for the next block.
		cut := n
		if !eof {
			for i := n - 1; i >= 0 && i >= n-utf8.UTFMax; i-- {
				if utf8.RuneStart(buf[i]) {
					if !utf8.FullRune(buf[i:n]) {
						cut = i
					}
					break
				}
			}
		}
		if !utf8.Valid(buf[:cut]) {
			return false, nil
		}
		if eof {
			return true, nil
		}
		carry = copy(buf, buf[cut:n])
	}
}
