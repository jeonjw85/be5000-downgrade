package ui

import (
	"bytes"
	"strings"
	"testing"
)

func TestColorize(t *testing.T) {
	if got := Colorize(StyleGreen, "done", false); got != "done" {
		t.Fatalf("disabled = %q", got)
	}
	if got := Colorize(StylePlain, "done", true); got != "done" {
		t.Fatalf("plain enabled = %q", got)
	}
	got := Colorize(StyleAlert, "ALERT", true)
	if !strings.HasPrefix(got, "\x1b[") || !strings.HasSuffix(got, "\x1b[0m") || !strings.Contains(got, "ALERT") {
		t.Fatalf("enabled = %q", got)
	}
}

func TestPrintNonTerminal(t *testing.T) {
	var buf bytes.Buffer
	Fprintln(&buf, StyleGreen, "✅ done")
	Fprintf(&buf, StyleRed, "%s: %d", "fail", 3)
	got := buf.String()
	if strings.Contains(got, "\x1b[") {
		t.Fatalf("unexpected ANSI in non-terminal output: %q", got)
	}
	if got != "✅ done\nfail: 3\n" {
		t.Fatalf("got = %q", got)
	}
}
