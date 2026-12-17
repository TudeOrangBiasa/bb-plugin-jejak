// Shell word splitting and command naming, ported from trace.ts
// shellCommands / commandWords / programOf. The TS heredoc regexes use
// backreferences, which RE2 cannot express, so heredoc replacement is a
// hand scanner with the same match semantics on ordinary input.
package main

import (
	"regexp"
	"strings"
	"unicode"
)

var (
	assignmentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	threadMsgRe  = regexp.MustCompile(`^\s*\[bb message from thread:([^\]\s]+)\]\s*`)
	systemMsgRe  = regexp.MustCompile(`^\s*\[bb system\]\s*`)
)

const heredocWord = "<<…"

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}
func isIdentChar(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

// parseHeredocMarker parses `<<-?[ \t]*(quote?)IDENT(quote?)rest-of-line`
// starting at s[start] (the first '<'). Returns ident, rest of first line,
// end of first line (index of '\n'), and ok.
func parseHeredocMarker(s string, start int) (ident, rest string, lineEnd int, ok bool) {
	j := start + 2
	if j < len(s) && s[j] == '-' {
		j++
	}
	for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
		j++
	}
	var quote byte
	if j < len(s) && (s[j] == '\'' || s[j] == '"') {
		quote = s[j]
		j++
	}
	if j >= len(s) || !isIdentStart(s[j]) {
		return "", "", 0, false
	}
	idStart := j
	for j < len(s) && isIdentChar(s[j]) {
		j++
	}
	ident = s[idStart:j]
	if quote != 0 {
		if j >= len(s) || s[j] != quote {
			return "", "", 0, false
		}
		j++
	}
	lineEnd = strings.IndexByte(s[j:], '\n')
	if lineEnd < 0 {
		return "", "", 0, false
	}
	lineEnd += j
	return ident, s[j:lineEnd], lineEnd, true
}

func isTerminatorLine(line, ident string) bool {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if !strings.HasPrefix(line[i:], ident) {
		return false
	}
	i += len(ident)
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	return i == len(line)
}

// replaceHeredocs mirrors trace.ts HEREDOC then UNTERMINATED_HEREDOC.
func replaceHeredocs(s string) string {
	// Pass 1: terminated heredocs -> "<<…" + rest of first line.
	var out strings.Builder
	i := 0
	for i < len(s) {
		idx := strings.Index(s[i:], "<<")
		if idx < 0 {
			out.WriteString(s[i:])
			break
		}
		idx += i
		ident, rest, lineEnd, ok := parseHeredocMarker(s, idx)
		termEnd := -1
		if ok {
			ls := lineEnd + 1
			for ls <= len(s) {
				le := strings.IndexByte(s[ls:], '\n')
				var line string
				var next int
				if le < 0 {
					line = s[ls:]
					next = len(s)
				} else {
					line = s[ls : ls+le]
					next = ls + le
				}
				if isTerminatorLine(line, ident) {
					termEnd = next
					break
				}
				if le < 0 {
					break
				}
				ls = next + 1
			}
		}
		if !ok || termEnd < 0 {
			out.WriteString(s[i : idx+1])
			i = idx + 1
			continue
		}
		out.WriteString(s[i:idx])
		out.WriteString(heredocWord)
		out.WriteString(rest)
		i = termEnd
	}
	s = out.String()
	// Pass 2: unterminated heredoc runs to end of string.
	for i := 0; i < len(s); {
		idx := strings.Index(s[i:], "<<")
		if idx < 0 {
			break
		}
		idx += i
		_, rest, _, ok := parseHeredocMarker(s, idx)
		if !ok {
			i = idx + 1
			continue
		}
		return s[:idx] + heredocWord + rest
	}
	return s
}

var setupCommands = map[string]bool{"cd": true, "export": true, "set": true, "source": true, ".": true, "mkdir": true, "true": true, ":": true}
var shellKeywords = map[string]bool{"for": true, "while": true, "until": true, "if": true, "case": true, "do": true, "then": true, "{": true, "(": true}

func writesFile(words []string) bool {
	if words[0] == "tee" {
		return true
	}
	if words[0] == "cat" {
		for _, w := range words {
			if w == heredocWord {
				return true
			}
		}
	}
	if words[0] == "cat" || words[0] == "echo" || words[0] == "printf" {
		for _, w := range words {
			if strings.HasPrefix(w, ">") {
				return true
			}
		}
	}
	return false
}

// shellCommands ports trace.ts shellCommands (rune-wise instead of UTF-16
// code-unit-wise; identical for BMP text).
func shellCommands(command string) [][]string {
	runes := []rune(command)
	commands := [][]string{}
	var words []string
	var word []rune
	inWord := false
	endWord := func() {
		if inWord {
			words = append(words, string(word))
		}
		word = nil
		inWord = false
	}
	endCommand := func() {
		endWord()
		if len(words) > 0 {
			commands = append(commands, words)
		}
		words = nil
	}
	runeAt := func(i int) rune {
		if i >= 0 && i < len(runes) {
			return runes[i]
		}
		return 0
	}
	for index := 0; index < len(runes); index++ {
		char := runes[index]
		next := runeAt(index + 1)
		switch {
		case char == '\'':
			end := len(runes)
			for k := index + 1; k < len(runes); k++ {
				if runes[k] == '\'' {
					end = k
					break
				}
			}
			word = append(word, runes[index+1:end]...)
			inWord = true
			index = end
		case char == '"':
			end := index + 1
			for ; end < len(runes) && runes[end] != '"'; end++ {
				if runes[end] == '\\' {
					nx := runeAt(end + 1)
					cand := nx
					if end+1 >= len(runes) {
						cand = 'x'
					}
					if cand == '"' || cand == '\\' || cand == '$' || cand == '`' {
						end++
					}
				}
				if end < len(runes) {
					word = append(word, runes[end])
				}
			}
			inWord = true
			index = end
		case (char == '$' && next == '(') || char == '`':
			depth := 0
			end := index
			for ; end < len(runes); end++ {
				current := runes[end]
				if char == '`' {
					if current == '`' && end > index {
						break
					}
				} else if current == ')' {
					depth--
					if depth == 0 {
						break
					}
				}
				if char != '`' && current == '(' {
					depth++
				}
			}
			hi := end + 1
			if hi > len(runes) {
				hi = len(runes)
			}
			word = append(word, runes[index:hi]...)
			inWord = true
			index = end
		case char == '\\':
			if next != '\n' {
				if index+1 < len(runes) {
					word = append(word, next)
				}
			}
			index++
		case char == '&' && (runeAt(index-1) == '>' || next == '>'):
			word = append(word, char)
			inWord = true
		case char == '\n' || char == ';' || char == '&' || char == '|':
			endCommand()
			if (char == '&' || char == '|') && next == char {
				index++
			}
		case unicode.IsSpace(char):
			endWord()
		case (char == '(' || char == ')' || char == '{' || char == '}') && !inWord:
			endCommand()
		default:
			word = append(word, char)
			inWord = true
		}
	}
	endCommand()
	return commands
}

// commandWords ports trace.ts commandWords.
func commandWords(command string) []string {
	for _, words := range shellCommands(replaceHeredocs(command)) {
		meaningful := make([]string, 0, len(words))
		for _, w := range words {
			if !assignmentRe.MatchString(w) {
				meaningful = append(meaningful, w)
			}
		}
		if len(meaningful) == 0 {
			continue
		}
		program := meaningful[0]
		if program == "" || strings.HasPrefix(program, "-") || setupCommands[program] || writesFile(meaningful) {
			continue
		}
		if shellKeywords[program] || strings.HasSuffix(program, "()") {
			return []string{}
		}
		return meaningful
	}
	return []string{}
}

func programOf(command string) string {
	words := commandWords(command)
	if len(words) > 0 {
		if b := basename(words[0]); b != "" {
			return b
		}
	}
	return "shell"
}

func basename(path string) string {
	parts := strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' })
	if len(parts) == 0 {
		return path
	}
	return parts[len(parts)-1]
}
