// Command langcheck fails when non-English text shows up in authored text.
//
// AGENTS.md section 1 requires every authored string in this repository to be
// English. This check scans tracked files for characters from the writing
// systems listed in ranges (Latin-1 and Latin Extended-A letters, Greek,
// Cyrillic, Hebrew, Arabic, Devanagari, Thai, Kana, CJK, Hangul) and reports
// them, apart from:
//
//   - lines carrying an explicit i18n-ignore marker
//   - localized artifacts (README.<tag>.md, docs/<tag>/, internal/i18n/<tag>.json)
//   - binary assets and the license text
//   - string literal contents in test files, which hold upstream payloads and
//     upstream values under assertion; test names, comments and code are checked
//
// `-commits <range>` checks commit messages instead of files, so a range that
// only shows up in metadata is caught too. The exemption list is documented in
// docs/ARCHITECTURE.md; the rule itself lives in AGENTS.md.
//
// Run it through `make lang`, which CI also executes.
package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/yilong-musk/feedmesh/tools/internal/textutil"
)

// scriptRange names a writing system that must not appear in authored text.
type scriptRange struct {
	lo, hi rune
	name   string
}

var ranges = []scriptRange{
	// Latin-1 letters: Spanish, French, German, Portuguese and Italian prose
	// fits here, so one of those languages would otherwise pass unnoticed.
	// Typographic symbols (guillemets, dashes, ellipsis, degree, multiplication)
	// sit outside these three spans and stay allowed.
	{0x00C0, 0x00D6, "Latin"},
	{0x00D8, 0x00F6, "Latin"},
	{0x00F8, 0x00FF, "Latin"},
	// Latin Extended-A letters.
	{0x0100, 0x017F, "Latin"},
	{0x0391, 0x03C9, "Greek"},
	{0x0400, 0x04FF, "Cyrillic"},
	{0x0590, 0x05FF, "Hebrew"},
	{0x0600, 0x06FF, "Arabic"},
	{0x0900, 0x097F, "Devanagari"},
	{0x0E00, 0x0E7F, "Thai"},
	{0x3040, 0x30FF, "Kana"},
	{0x3400, 0x4DBF, "CJK"},
	{0x4E00, 0x9FFF, "CJK"},
	{0xAC00, 0xD7AF, "Hangul"},
	{0xF900, 0xFAFF, "CJK"},
}

const (
	marker    = "i18n-ignore"
	maxColumn = 120
)

// languageCodes are the ISO 639-1 codes a localized artifact may use. A path
// segment is a language tag only when it is one of these, optionally followed
// by region or script subtags: that keeps docs/api/ and docs/net/ English,
// which a bare two-to-three-letter pattern would wrongly exempt.
var languageCodes = map[string]bool{
	"ar": true, "bg": true, "bn": true, "ca": true, "cs": true, "da": true,
	"de": true, "el": true, "en": true, "es": true, "et": true, "fa": true,
	"fi": true, "fr": true, "he": true, "hi": true, "hr": true, "hu": true,
	"id": true, "it": true, "ja": true, "ko": true, "lt": true, "lv": true,
	"ms": true, "nl": true, "no": true, "pl": true, "pt": true, "ro": true,
	"ru": true, "sk": true, "sl": true, "sr": true, "sv": true, "th": true,
	"tr": true, "uk": true, "vi": true, "zh": true,
}

var (
	skipSuffixes = []string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".ico", ".pdf"}
	skipPaths    = []string{"docs/assets/"}
	skipFiles    = map[string]bool{"LICENSE": true}

	commitHeader = regexp.MustCompile(`^\x01([0-9a-f]+)\x02`)
)

func main() {
	commits := flag.String("commits", "", "check commit messages in this git revision range instead of files")
	flag.Parse()

	var hits int
	var err error
	if *commits != "" {
		hits, err = checkCommits(*commits)
	} else {
		hits, err = checkTree()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "language check: %v\n", err)
		os.Exit(2)
	}

	if hits > 0 {
		fmt.Fprintf(os.Stderr, "\n%d line(s) contain non-English text. See AGENTS.md section 1: authored text stays English, translations live in separate localized files, and upstream data uses an i18n-ignore marker.\n", hits)
		os.Exit(1)
	}
	fmt.Println("language check: no non-English scripts in authored text")
}

// checkTree checks every tracked file that is not exempt.
func checkTree() (int, error) {
	paths, err := trackedFiles()
	if err != nil {
		return 0, err
	}
	hits := 0
	for _, path := range paths {
		if skipped(path) {
			continue
		}
		n, err := checkFile(path, strings.HasSuffix(path, "_test.go"))
		if err != nil {
			return hits, err
		}
		hits += n
	}
	return hits, nil
}

// checkFile reports the offending lines of one file and returns how many it
// found. In a test file the contents of string literals are dropped first:
// fixtures are captured upstream data, while names, comments and code are
// authored text like anywhere else.
func checkFile(path string, testFile bool) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	if !utf8.Valid(data) {
		// Binary files are not authored text.
		return 0, nil
	}
	scanner := bufio.NewScanner(bytes.NewReader(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))))
	scanner.Buffer(make([]byte, 0, 64<<10), 8<<20)

	hits := 0
	inRaw := false
	for number := 1; scanner.Scan(); number++ {
		line := scanner.Text()
		text := line
		if testFile {
			text, inRaw = stripLiterals(line, inRaw)
		}
		if strings.Contains(line, marker) {
			continue
		}
		names := offending(text)
		if len(names) == 0 {
			continue
		}
		hits++
		fmt.Printf("%s:%d: %s text: %s\n", path, number, strings.Join(names, "/"), textutil.Head(strings.TrimSpace(line), maxColumn))
	}
	if err := scanner.Err(); err != nil {
		return hits, fmt.Errorf("%s: %w", path, err)
	}
	return hits, nil
}

// stripLiterals removes string literal content from a line of Go, carrying the
// raw-string state across lines. Escapes are not interpreted: the goal is to
// keep authored text and drop data.
func stripLiterals(line string, inRaw bool) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if inRaw {
			if ch == '`' {
				inRaw = false
			}
			continue
		}
		switch ch {
		case '`':
			inRaw = true
		case '"', '\'':
			quote := ch
			i++
			for i < len(line) {
				if line[i] == '\\' {
					i += 2
					continue
				}
				if line[i] == quote {
					break
				}
				i++
			}
			b.WriteByte(quote)
			b.WriteByte(quote)
		case '/':
			if i+1 < len(line) && line[i+1] == '/' {
				// A trailing comment is authored text: keep it.
				b.WriteString(line[i:])
				return b.String(), inRaw
			}
			b.WriteByte(ch)
		default:
			b.WriteByte(ch)
		}
	}
	return b.String(), inRaw
}

// checkCommits reports commit messages in range that carry non-English text.
func checkCommits(revRange string) (int, error) {
	cmd := exec.Command("git", "log", "--format=%x01%h%x02%B%x03", revRange)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return 0, fmt.Errorf("git log %s: %w", revRange, err)
	}
	hits := 0
	for _, entry := range strings.Split(out.String(), "\x03") {
		entry = strings.TrimLeft(entry, "\n")
		if strings.TrimSpace(entry) == "" {
			continue
		}
		sha := "?"
		if m := commitHeader.FindStringSubmatch(entry); m != nil {
			sha = m[1]
			entry = entry[len(m[0]):]
		}
		for number, line := range strings.Split(entry, "\n") {
			if strings.Contains(line, marker) {
				continue
			}
			names := offending(line)
			if len(names) == 0 {
				continue
			}
			hits++
			fmt.Printf("commit %s line %d: %s text: %s\n", sha, number+1, strings.Join(names, "/"), textutil.Head(strings.TrimSpace(line), maxColumn))
		}
	}
	return hits, nil
}

// trackedFiles lists every file git knows about, NUL-separated so paths with
// spaces survive.
func trackedFiles() ([]string, error) {
	var out bytes.Buffer
	cmd := exec.Command("git", "ls-files", "-z")
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git ls-files: %w", err)
	}
	var paths []string
	for _, p := range strings.Split(out.String(), "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths, nil
}

// skipped reports whether a tracked path is exempt from the language gate.
func skipped(path string) bool {
	if skipFiles[path] {
		return true
	}
	for _, prefix := range skipPaths {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	for _, suffix := range skipSuffixes {
		if strings.HasSuffix(path, suffix) {
			return true
		}
	}
	return localized(path)
}

// localized reports whether path is a localized artifact: a separate file, never
// an edit of the English original. Localized copies live in README.<tag>.md,
// docs/<tag>/ and internal/i18n/<tag>.json.
func localized(path string) bool {
	switch {
	case strings.HasPrefix(path, "internal/i18n/"):
		return isLanguageFile(strings.TrimPrefix(path, "internal/i18n/"), ".json")
	case strings.HasPrefix(path, "docs/"):
		segments := strings.Split(strings.TrimPrefix(path, "docs/"), "/")
		return len(segments) > 1 && isLanguageTag(segments[0])
	case strings.HasPrefix(path, "README."):
		return isLanguageFile(strings.TrimPrefix(path, "README."), ".md")
	}
	return false
}

// isLanguageFile reports whether name is <tag><suffix> for a language tag.
func isLanguageFile(name, suffix string) bool {
	base, ok := strings.CutSuffix(name, suffix)
	if !ok {
		return false
	}
	return isLanguageTag(base)
}

// isLanguageTag reports whether tag is a language tag: a known ISO 639-1 code,
// optionally followed by region or script subtags ("zh-CN", "pt-BR").
func isLanguageTag(tag string) bool {
	parts := strings.Split(tag, "-")
	if len(parts) == 0 || !languageCodes[parts[0]] {
		return false
	}
	for _, part := range parts[1:] {
		if part == "" || len(part) > 8 {
			return false
		}
	}
	return true
}

// offending returns the sorted names of the writing systems found in text.
func offending(text string) []string {
	seen := map[string]bool{}
	for _, ch := range text {
		for _, r := range ranges {
			if ch >= r.lo && ch <= r.hi {
				seen[r.name] = true
				break
			}
		}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)
	return names
}
