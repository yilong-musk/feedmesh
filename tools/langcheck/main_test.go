package main

import (
	"reflect"
	"testing"
)

func TestOffending(t *testing.T) {
	tests := []struct {
		name string
		text string
		want []string
	}{
		{"plain English", "The service listens on loopback.", nil},
		{"CJK", "保暖内衣", []string{"CJK"}},
		{"Cyrillic", "Привет", []string{"Cyrillic"}},
		{"Kana", "テスト", []string{"Kana"}},
		{"Hangul", "안녕", []string{"Hangul"}},
		{"mixed scripts report each once", "中文 Привет 中文", []string{"CJK", "Cyrillic"}},
		{"punctuation and symbols are fine", "-> … — © ° ×", nil},
		{"German prose is caught", "Größe der Datei", []string{"Latin"}},
		{"Spanish prose is caught", "está en español", []string{"Latin"}},
		{"Greek prose is caught", "Αυτό είναι ελληνικό", []string{"Greek"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := offending(tc.text); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("offending(%q) = %v, want %v", tc.text, got, tc.want)
			}
		})
	}
}

func TestSkipped(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"internal/feed/model.go", false},
		{"docs/API.md", false},
		{"README.md", false},
		{"internal/feed/smzdm_test.go", false},
		{"docs/assets/diagram.png", true},
		{"docs/assets/notes.md", true},
		{"LICENSE", true},
		{"README.zh-CN.md", true},
		{"README.ja.md", true},
		{"docs/zh-CN/API.md", true},
		{"internal/i18n/zh-CN.json", true},
		{"docs/assetsx/notes.md", false},
		// An English directory name is not a language tag.
		{"docs/api/gateway.md", false},
		{"docs/net/notes.md", false},
		{"docs/tools/x.md", false},
		// A tag is a language code, optionally with a region.
		{"README.de.md", true},
		{"docs/de/guide.md", true},
	}

	for _, tc := range tests {
		if got := skipped(tc.path); got != tc.want {
			t.Errorf("skipped(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestStripLiterals(t *testing.T) {
	tests := []struct {
		name      string
		line      string
		inRaw     bool
		want      string
		wantInRaw bool
	}{
		{
			name: "fixture content is dropped",
			line: "fixture := `snowman \u2603 text`",
			want: "fixture := ",
		},
		{
			name: "trailing comment survives",
			line: "x := `data` // keep this comment",
			want: "x :=  // keep this comment",
		},
		{
			name: "quoted value is dropped, surrounding code kept",
			line: "if got != \"value\" {",
			want: "if got != \"\" {",
		},
		{
			name:      "raw string state continues across lines",
			line:      "var fixture = `line one",
			want:      "var fixture = ",
			wantInRaw: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, inRaw := stripLiterals(tc.line, tc.inRaw)
			if got != tc.want || inRaw != tc.wantInRaw {
				t.Fatalf("stripLiterals(%q) = %q, %v; want %q, %v", tc.line, got, inRaw, tc.want, tc.wantInRaw)
			}
		})
	}
}

func TestIsLanguageTag(t *testing.T) {
	for _, tag := range []string{"de", "zh-CN", "zh-TW", "pt-BR", "sr-Latn"} {
		if !isLanguageTag(tag) {
			t.Errorf("isLanguageTag(%q) = false, want true", tag)
		}
	}
	for _, tag := range []string{"api", "net", "tools", "assets", "", "zh-CN-", "-CN"} {
		if isLanguageTag(tag) {
			t.Errorf("isLanguageTag(%q) = true, want false", tag)
		}
	}
}
