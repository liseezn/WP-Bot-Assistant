package bindingcode

import (
	"strings"
	"testing"
)

func TestGenerate(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 20; i++ {
		code, err := Generate()
		if err != nil {
			t.Fatalf("Generate() error = %v", err)
		}
		if len(code) != Length {
			t.Fatalf("code = %q, want %d chars", code, Length)
		}
		if strings.ContainsAny(code, "IO01") {
			t.Fatalf("code %q contains ambiguous characters", code)
		}
		if seen[code] {
			t.Fatalf("duplicate code %q", code)
		}
		seen[code] = true
		if normalized, ok := Normalize(code); !ok || normalized != code {
			t.Fatalf("generated code %q does not normalize to itself", code)
		}
	}
}

func TestNormalize(t *testing.T) {
	valid := []struct {
		input string
		want  string
	}{
		{input: "ABCD-EFGH", want: "ABCDEFGH"},
		{input: "abcd efgh", want: "ABCDEFGH"},
		{input: " AE23-K7QM ", want: "AE23K7QM"},
	}
	for _, testCase := range valid {
		normalized, ok := Normalize(testCase.input)
		if !ok || normalized != testCase.want {
			t.Fatalf("Normalize(%q) = %q, %t; want %q", testCase.input, normalized, ok, testCase.want)
		}
	}

	invalid := []string{"", "ABC", "ABCD-EFGHI", "ABCD-EFG0", "ABCD-EFGI", "ABCD-EFG!"}
	for _, input := range invalid {
		if normalized, ok := Normalize(input); ok {
			t.Fatalf("Normalize(%q) = %q, want rejection", input, normalized)
		}
	}
}

func TestHash(t *testing.T) {
	first := Hash("ABCD-EFGH")
	second := Hash("abcd efgh")
	if first == "" || first != second {
		t.Fatalf("hash = %q / %q, want stable non-empty", first, second)
	}
	if len(first) != 64 {
		t.Fatalf("hash length = %d, want 64 hex chars", len(first))
	}
	if Hash("not-a-code") != "" {
		t.Fatal("malformed code must hash to empty string")
	}
}

func TestFormat(t *testing.T) {
	if got := Format("ABCDEFGH"); got != "ABCD-EFGH" {
		t.Fatalf("Format() = %q", got)
	}
	if got := Format("short"); got != "short" {
		t.Fatalf("Format(short) = %q", got)
	}
}
