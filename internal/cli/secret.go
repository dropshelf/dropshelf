package cli

import (
	"bytes"
	"errors"
	"io"
	"unicode/utf8"
)

// ErrCancelled is a hidden read the person ended with Ctrl-C.
var ErrCancelled = errors.New("cancelled")

// ReadHiddenLine reads one line typed at a terminal in raw mode, where nothing is echoed and keys
// arrive as bytes: Enter ends the line, Ctrl-C cancels (ErrCancelled), and Ctrl-D on an empty line is
// the end of input (io.EOF). The keys that edit a line in a terminal's own line mode still do:
// Backspace deletes the last character, Ctrl-U the whole line, Ctrl-W the last word. Any other control
// key, and the escape sequence an arrow or function key sends, is dropped rather than read as part of
// the token. Raw mode is what lets Ctrl-C and Ctrl-D work at all: a terminal that only stops echoing
// leaves Ctrl-C to a signal the CLI catches and Ctrl-D to a read that answers nothing. The caller
// sets raw mode and restores the terminal.
func ReadHiddenLine(r io.Reader) (string, error) {
	var line []byte
	// esc is where an escape sequence stands: 0 none, 1 after ESC, 2 inside CSI ("ESC ["), 3 after
	// SS3 ("ESC O"), whose next byte ends it.
	esc := 0
	b := make([]byte, 1)
	for {
		n, err := r.Read(b)
		if n == 1 {
			c := b[0]
			switch {
			case esc == 1:
				esc = map[byte]int{'[': 2, 'O': 3}[c]
			case esc == 2:
				if c >= 0x40 && c <= 0x7e {
					esc = 0
				}
			case esc == 3:
				esc = 0
			case c == '\r' || c == '\n':
				return string(line), nil
			case c == 0x03: // Ctrl-C
				return "", ErrCancelled
			case c == 0x04: // Ctrl-D
				if len(line) == 0 {
					return "", io.EOF
				}
			case c == 0x7f || c == '\b':
				if len(line) > 0 {
					_, size := utf8.DecodeLastRune(line)
					line = line[:len(line)-size]
				}
			case c == 0x15: // Ctrl-U
				line = line[:0]
			case c == 0x17: // Ctrl-W
				line = bytes.TrimRight(line, " ")
				line = line[:bytes.LastIndexByte(line, ' ')+1]
			case c == 0x1b:
				esc = 1
			case c < 0x20:
				// another control key: not part of a token
			default:
				line = append(line, c)
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) && len(line) > 0 {
				return string(line), nil
			}
			return "", err
		}
	}
}
