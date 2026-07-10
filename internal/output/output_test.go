package output

import "testing"

func TestLine(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"plain text", "plain text"},
		{"", ""},
		{"  padded  ", "padded"},
		// Newlines collapse: a remote string can't forge extra output lines.
		{"first\nsecond\rthird", "first second third"},
		// ANSI escape introducers are dropped (the printable remnant is inert).
		{"red\x1b[31mtext", "red [31mtext"},
		{"del\x7fchar", "del char"},
		// C1 controls (U+0080-U+009F) are terminal-significant too; U+009B is CSI.
		{"osc\u009bpayload", "osc payload"},
		{"tabs\tand\t\tspaces", "tabs and spaces"},
	}
	for _, c := range cases {
		if got := Line(c.in); got != c.want {
			t.Errorf("Line(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestText(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"multi\nline\ttext", "multi\nline\ttext"}, // structure preserved
		{"crlf\r\nline", "crlf\nline"},
		{"esc\x1b[2Jseq", "esc[2Jseq"},
		{"del\x7f", "del"},
		{"c1\u0085control", "c1control"},
	}
	for _, c := range cases {
		if got := Text(c.in); got != c.want {
			t.Errorf("Text(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
