package cli

import (
	"errors"
	"io"
)

// ErrCancelled is a hidden read the person ended with Ctrl-C.
var ErrCancelled = errors.New("cancelled")

// ReadHiddenLine reads one line typed at a terminal in raw mode, where nothing is echoed and keys
// arrive as bytes: Enter ends the line, Backspace deletes the last character, Ctrl-C cancels
// (ErrCancelled), and Ctrl-D on an empty line is the end of input (io.EOF). Raw mode is what lets
// both keys work: a terminal that only stops echoing leaves Ctrl-C to a signal the CLI catches and
// Ctrl-D to a read that answers nothing, and the prompt cannot be left. The caller sets raw mode and
// restores the terminal.
func ReadHiddenLine(r io.Reader) (string, error) {
	var line []byte
	b := make([]byte, 1)
	for {
		n, err := r.Read(b)
		if n == 1 {
			switch c := b[0]; c {
			case '\r', '\n':
				return string(line), nil
			case 0x03: // Ctrl-C
				return "", ErrCancelled
			case 0x04: // Ctrl-D
				if len(line) == 0 {
					return "", io.EOF
				}
			case 0x7f, '\b':
				if len(line) > 0 {
					line = line[:len(line)-1]
				}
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
