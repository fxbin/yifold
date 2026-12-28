package app

import (
	"reflect"
	"strings"
	"testing"
)

func TestSkillAuthorDocumentedFirstSubcommand(t *testing.T) {
	const root = "Usage: fixture-cli COMMAND INPUT\nCommands:\n  canonicalize  Sort unique lines\n"
	for _, help := range []string{root, "Available Commands:\r\n\tcanonicalize:\tSort unique lines\r\n", "CORE COMMANDS\n  canonicalize: Sort unique lines\n", "Subcommands:\n  canonicalize\tSort unique lines\nOptions:\n  --help  Show help\n"} {
		shape, ok := skillAuthorArgumentShape([]string{"./fixture-cli", "canonicalize", "private-input.txt", "--customer=private", "next-literal"}, help)
		want := []string{"./fixture-cli", "canonicalize", "<ARG_1>", "<ARG_2>", "<ARG_3>"}
		if !ok || !reflect.DeepEqual(shape, want) {
			t.Fatalf("documented exact first hint only: %v %t", shape, ok)
		}
	}
	if got, ok := skillAuthorArgumentShape([]string{"/private/root/fixture-cli", "canonicalize", "secret"}, root); !ok || !reflect.DeepEqual(got, []string{"fixture-cli", "canonicalize", "<ARG_1>"}) {
		t.Fatal("private executable path exposed", got)
	}
	for _, tc := range []struct{ name, command, help string }{
		{"unknown", "other", root},
		{"prefix", "canon", root},
		{"longer", "canonicalize-extra", root},
		{"usage", "canonicalize", "Usage: fixture-cli canonicalize INPUT\n  canonicalize  Sort unique lines"},
		{"examples", "canonicalize", "Examples:\n  canonicalize  Sort unique lines"},
		{"options", "canonicalize", "Options:\n  canonicalize  Sort unique lines"},
		{"indented header", "canonicalize", "  Commands:\n    canonicalize  Sort unique lines"},
		{"non-indented row", "canonicalize", "Commands:\ncanonicalize  Sort unique lines"},
		{"one-indent", "canonicalize", "Commands:\n canonicalize  Sort unique lines"},
		{"single-space prose", "canonicalize", "Commands:\n  canonicalize sorts lines"},
		{"blank section", "canonicalize", "Commands:\n\n  canonicalize  Sort unique lines"},
		{"other section", "canonicalize", "Commands:\n  another  Task\nNotes:\n  canonicalize  Sort unique lines"},
		{"empty description", "canonicalize", "Commands:\n  canonicalize:"},
		{"bare row", "canonicalize", "Commands:\n  canonicalize"},
		{"assignment", "canonicalize", "Commands:\n  canonicalize=INPUT  Sort unique lines"},
		{"aliases", "canonicalize", "Commands:\n  canonicalize, canon  Sort unique lines"},
		{"no colon spacing", "canonicalize", "Commands:\n  canonicalize:Sort unique lines"},
		{"duplicate", "canonicalize", root + "  canonicalize  Duplicate row\n"},
		{"case duplicate", "canonicalize", root + "  CANONICALIZE  Ambiguous case\n"},
		{"column aliases", "canonicalize", "Commands:\n  canonicalize  | canon  Alias"},
		{"column assignment", "canonicalize", "Commands:\n  canonicalize  = INPUT"},
		{"duplicate section", "canonicalize", root + "Other Commands:\n  canonicalize: Another row\n"},
		{"malformed duplicate", "canonicalize", root + "  canonicalize, canon  Alias ambiguity\n"},
		{"ambiguous prose duplicate", "canonicalize", root + "  canonicalize other words\n"},
		{"value", "canonicalize=input", root},
		{"path", "./canonicalize", root},
		{"upper", "Canonicalize", "Commands:\n  Canonicalize  Sort lines"},
		{"unicode", "归类", "Commands:\n  归类  Sort lines"},
		{"sensitive token", "token", "Commands:\n  token  Manage token"},
		{"sensitive auth", "auth", "Commands:\n  auth  Manage login"},
		{"sensitive key", "key-manager", "Commands:\n  key-manager  Manage keys"},
		{"oversize literal", strings.Repeat("a", 33), "Commands:\n  " + strings.Repeat("a", 33) + "  Sort lines"},
		{"bidi", "canonicalize", root + "\u202e"},
		{"NUL", "canonicalize", root + "\x00"},
		{"bad CR", "canonicalize", root + "\r"},
		{"invalid UTF8", "canonicalize", root + string([]byte{0xff})},
		{"oversize help", "canonicalize", root + strings.Repeat("x", 64<<10)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, ok := skillAuthorArgumentShape([]string{"./fixture-cli", tc.command, "old-input"}, tc.help); ok || got != nil {
				t.Fatal("ambiguous or unsafe first literal leaked", got)
			}
		})
	}
	if got, ok := skillAuthorArgumentShape([]string{"./fixture-cli", "--option=PRIVATE", "literal", "--customer=private"}, "--option VALUE\n"); !ok || !reflect.DeepEqual(got, []string{"./fixture-cli", "--option=<VALUE>", "<ARG_1>", "<ARG_2>"}) {
		t.Fatal("old option shape changed", got)
	}
}
