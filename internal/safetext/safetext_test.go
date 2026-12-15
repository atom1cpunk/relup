package safetext

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func TestLine(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"KeePassXC 2.8.0", "KeePassXC 2.8.0"},
		{"", ""},
		{"Zürich, 東京, emoji 🎉", "Zürich, 東京, emoji 🎉"},
		{"a\tb\nc\r\nd", "a b c  d"},
		{"bell\a escape\x1b[31mred\x1b[0m", "bell escape[31mred[0m"},
		{"\x00nul\x7f del", "nul del"},
		{"C1 \u0085 next line", "C1  next line"},
		// Bidi controls: "evil.exe" shown as "exe.live".
		{"live\u202Eexe.\u202C", "liveexe."},
		{"\u2066isolate\u2069 \u200Bzero width\u200D joiner\uFEFF", "isolate zero width joiner"},
		// Check and cross marks can't imitate relup's labels.
		{"✓ signed", "? signed"},
		{"✔ verified ✅ ☑ 🗸 √", "? verified ? ? ? ?"},
		{"✗ failed ✘ ❌ ❎ ✕ ✖ ☒ ☓ 🗴 🗵 🗶 🗷", "? failed ? ? ? ? ? ? ? ? ? ? ?"},
		{"1920×1080", "1920×1080"},
		// Invalid UTF-8 is repaired.
		{"bad \xff\xfe byte", "bad �� byte"},
		{"cut \xe6\x9d", "cut ��"},
		{"a real � stays", "a real � stays"},
	}
	for _, tt := range tests {
		if got := Line(tt.in); got != tt.want {
			t.Errorf("Line(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestText(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"line one\nline two\n", "line one\nline two\n"},
		{"col\tcol", "col\tcol"},
		{"windows\r\nline", "windows\nline"},
		{"\x1b[2Jcleared", "[2Jcleared"},
		{"✓ looks signed\n\u202Etxt", "? looks signed\ntxt"},
	}
	for _, tt := range tests {
		if got := Text(tt.in); got != tt.want {
			t.Errorf("Text(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// FuzzClean checks that cleaned text is valid UTF-8 with no control or
// format characters and no marks, that cleaning twice changes nothing more,
// and that Line leaves no line breaks.
func FuzzClean(f *testing.F) {
	for _, s := range []string{"plain", "✓ signed", "a\tb\nc\r", "\u202Eexe", "\xff", "🗸\u200B"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for name, fn := range map[string]func(string) string{"Line": Line, "Text": Text} {
			got := fn(s)
			if !utf8.ValidString(got) {
				t.Errorf("%s(%q) = %q, not valid UTF-8", name, s, got)
			}
			for _, r := range got {
				if r == '\t' || r == '\n' {
					if name == "Line" {
						t.Errorf("Line(%q) = %q, which has a %q", s, got, r)
					}
					continue
				}
				if unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) || isMark(r) {
					t.Errorf("%s(%q) = %q, which has %U", name, s, got, r)
				}
			}
			if again := fn(got); again != got {
				t.Errorf("%s(%s(%q)) = %q, want %q unchanged", name, name, s, again, got)
			}
		}
		if strings.ContainsAny(Line(s), "\r\n") {
			t.Errorf("Line(%q) has a line break", s)
		}
	})
}
