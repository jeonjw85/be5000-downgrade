package ui

import (
	"fmt"
	"io"
	"os"
)

type Style string

const (
	StylePlain  Style = ""
	StyleRed    Style = "1;31"
	StyleGreen  Style = "1;32"
	StyleYellow Style = "1;33"
	StyleCyan   Style = "1;36"
	StyleAlert  Style = "1;97;41"
)

// IsTerminal reports whether w is a character device like a TTY.
func IsTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// Colorize wraps text with an ANSI color sequence when enabled.
func Colorize(style Style, text string, enabled bool) string {
	if !enabled || style == StylePlain {
		return text
	}
	return "\x1b[" + string(style) + "m" + text + "\x1b[0m"
}

// Fprintln prints text with optional color when w is a terminal.
func Fprintln(w io.Writer, style Style, text string) {
	fmt.Fprintln(w, Colorize(style, text, IsTerminal(w)))
}

// Fprintf formats and prints text with optional color when w is a terminal.
func Fprintf(w io.Writer, style Style, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	fmt.Fprintln(w, Colorize(style, msg, IsTerminal(w)))
}
