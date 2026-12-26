package tui

import (
	"cmp"
	"strings"
	"unicode"
)

const (
	kindEOF detailKind = iota
	kindSpace
	kindWord
	kindPunct
)

type detailKind int

type detailPos struct {
	line, col int
}

func (p detailPos) coords() [2]int { return [2]int{p.line, p.col} }
func posFrom(c [2]int) detailPos   { return detailPos{line: c[0], col: c[1]} }

func clampDetailPos(lines []string, p detailPos) detailPos {
	if len(lines) == 0 {
		return detailPos{}
	}
	p.line = min(max(p.line, 0), len(lines)-1)
	p.col = min(max(p.col, 0), runeCount(lines[p.line]))
	return p
}

func compareDetailPos(a, b detailPos) int {
	return cmp.Or(cmp.Compare(a.line, b.line), cmp.Compare(a.col, b.col))
}

func detailRuneAt(lines []string, p detailPos) (rune, bool) {
	if p.line < 0 || p.line >= len(lines) {
		return 0, false
	}
	runes := []rune(lines[p.line])
	if p.col < 0 || p.col >= len(runes) {
		return 0, false
	}
	return runes[p.col], true
}

func kindAt(lines []string, p detailPos) detailKind {
	if p.line < 0 || p.line >= len(lines) {
		return kindEOF
	}
	runes := []rune(lines[p.line])
	if p.col < 0 || p.col > len(runes) {
		return kindEOF
	}
	if p.col == len(runes) {
		return kindSpace
	}
	r := runes[p.col]
	if unicode.IsSpace(r) {
		return kindSpace
	}
	if r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) {
		return kindWord
	}
	return kindPunct
}

func wordClass(kind detailKind, big bool) detailKind {
	if big && kind == kindPunct {
		return kindWord
	}
	return kind
}

func stepPos(lines []string, p detailPos, dir int) (detailPos, bool) {
	if len(lines) == 0 || p.line < 0 || p.line >= len(lines) {
		return p, false
	}
	if dir > 0 {
		if p.col < runeCount(lines[p.line]) {
			return detailPos{p.line, p.col + 1}, true
		}
		if p.line+1 < len(lines) {
			return detailPos{p.line + 1, 0}, true
		}
		return p, false
	}
	if p.col > 0 {
		return detailPos{p.line, p.col - 1}, true
	}
	if p.line > 0 {
		return detailPos{p.line - 1, runeCount(lines[p.line-1])}, true
	}
	return p, false
}

func skipWhile(lines []string, p detailPos, dir int, keep func(detailKind) bool) detailPos {
	for {
		if k := kindAt(lines, p); k == kindEOF || !keep(k) {
			return p
		}
		next, ok := stepPos(lines, p, dir)
		if !ok {
			return p
		}
		p = next
	}
}

func runEdge(lines []string, p detailPos, dir int, big bool, kind detailKind) detailPos {
	for {
		next, ok := stepPos(lines, p, dir)
		if !ok || wordClass(kindAt(lines, next), big) != kind {
			return p
		}
		p = next
	}
}

func atWordEnd(lines []string, p detailPos, big bool) bool {
	kind := wordClass(kindAt(lines, p), big)
	if kind == kindSpace || kind == kindEOF {
		return false
	}
	next, ok := stepPos(lines, p, 1)
	return !ok || wordClass(kindAt(lines, next), big) != kind
}

func wordForward(lines []string, p detailPos, big bool) detailPos {
	p = clampDetailPos(lines, p)
	start := p
	if kind := wordClass(kindAt(lines, p), big); kind != kindSpace && kind != kindEOF {
		p = skipWhile(lines, p, 1, func(k detailKind) bool { return wordClass(k, big) == kind })
	}
	p = skipWhile(lines, p, 1, func(k detailKind) bool { return k == kindSpace })
	if k := kindAt(lines, p); k == kindEOF || wordClass(k, big) == kindSpace {
		return start
	}
	return p
}

func wordBack(lines []string, p detailPos, big bool) detailPos {
	p = clampDetailPos(lines, p)
	prev, ok := stepPos(lines, p, -1)
	if !ok {
		return p
	}
	p = skipWhile(lines, prev, -1, func(k detailKind) bool { return k == kindSpace })
	if kind := wordClass(kindAt(lines, p), big); kind != kindSpace && kind != kindEOF {
		return runEdge(lines, p, -1, big, kind)
	}
	return p
}

func wordEnd(lines []string, p detailPos, big bool) detailPos {
	p = clampDetailPos(lines, p)
	start := p
	if k := kindAt(lines, p); k == kindSpace || k == kindEOF || atWordEnd(lines, p, big) {
		next, ok := stepPos(lines, p, 1)
		if !ok {
			return start
		}
		p = skipWhile(lines, next, 1, func(k detailKind) bool { return k == kindSpace })
		if k2 := kindAt(lines, p); k2 == kindSpace || k2 == kindEOF {
			return start
		}
	}
	return runEdge(lines, p, 1, big, wordClass(kindAt(lines, p), big))
}

func lineBegin(p detailPos) detailPos { return detailPos{line: p.line} }

func lineFirstNonBlank(lines []string, p detailPos) detailPos {
	p = clampDetailPos(lines, p)
	for i, r := range []rune(lines[p.line]) {
		if !unicode.IsSpace(r) {
			return detailPos{p.line, i}
		}
	}
	return detailPos{line: p.line}
}

func lineEnd(lines []string, p detailPos) detailPos {
	p = clampDetailPos(lines, p)
	return detailPos{p.line, runeCount(lines[p.line])}
}

func isBlankLine(line string) bool { return strings.TrimSpace(line) == "" }

func paraForward(lines []string, p detailPos) detailPos {
	p = clampDetailPos(lines, p)
	if len(lines) == 0 {
		return p
	}
	i, n := p.line, len(lines)
	if isBlankLine(lines[i]) {
		for i < n && isBlankLine(lines[i]) {
			i++
		}
	}
	for i < n && !isBlankLine(lines[i]) {
		i++
	}
	if i >= n {
		return detailPos{n - 1, runeCount(lines[n-1])}
	}
	return detailPos{i, 0}
}

func paraBack(lines []string, p detailPos) detailPos {
	p = clampDetailPos(lines, p)
	if len(lines) == 0 {
		return p
	}
	i := p.line
	if isBlankLine(lines[i]) {
		for i > 0 && isBlankLine(lines[i]) {
			i--
		}
	}
	for i > 0 && !isBlankLine(lines[i]) {
		i--
	}
	return detailPos{i, 0}
}

var bracketMates = map[rune]rune{'(': ')', '[': ']', '{': '}', ')': '(', ']': '[', '}': '{'}

func matchBracket(lines []string, p detailPos) (detailPos, bool) {
	p = clampDetailPos(lines, p)
	if p.line < 0 || p.line >= len(lines) {
		return p, false
	}
	runes := []rune(lines[p.line])
	idx := -1
	var br rune
	for i := p.col; i < len(runes); i++ {
		if _, ok := bracketMates[runes[i]]; ok {
			idx, br = i, runes[i]
			break
		}
	}
	if idx < 0 {
		return p, false
	}
	mate, dir := bracketMates[br], 1
	if br == ')' || br == ']' || br == '}' {
		dir = -1
	}
	cur, depth := detailPos{p.line, idx}, 1
	for {
		next, stepped := stepPos(lines, cur, dir)
		if !stepped {
			return detailPos{p.line, idx}, false
		}
		cur = next
		r, ok := detailRuneAt(lines, cur)
		if !ok {
			continue
		}
		if r == br {
			depth++
		} else if r == mate {
			depth--
			if depth == 0 {
				return cur, true
			}
		}
	}
}

func findChar(lines []string, p detailPos, ch rune, forward, till bool, count int) (detailPos, bool) {
	p, count = clampDetailPos(lines, p), max(1, count)
	if p.line < 0 || p.line >= len(lines) {
		return p, false
	}
	runes, step := []rune(lines[p.line]), -1
	if forward {
		step = 1
	}
	found := 0
	for i := p.col + step; i >= 0 && i < len(runes); i += step {
		if runes[i] != ch {
			continue
		}
		found++
		if found < count {
			continue
		}
		dest := i
		if till {
			dest -= step
		}
		if dest == p.col || dest < 0 || dest > len(runes) {
			return p, false
		}
		return detailPos{p.line, dest}, true
	}
	return p, false
}

func flipFindCmd(cmd string) string {
	if flipped, ok := map[string]string{"f": "F", "F": "f", "t": "T", "T": "t"}[cmd]; ok {
		return flipped
	}
	return cmd
}

func inclusiveMotion(cmd string) bool {
	return cmd == "e" || cmd == "E" || cmd == "f" || cmd == "t" || cmd == "$"
}

func bumpExclusive(lines []string, p detailPos) detailPos {
	p = clampDetailPos(lines, p)
	if p.line >= 0 && p.line < len(lines) && p.col < runeCount(lines[p.line]) {
		return detailPos{p.line, p.col + 1}
	}
	return p
}

func visualExclusiveEnd(lines []string, origin, dest detailPos) detailPos {
	dest = clampDetailPos(lines, dest)
	if compareDetailPos(dest, origin) < 0 {
		return dest
	}
	return bumpExclusive(lines, dest)
}

func wordRange(lines []string, p detailPos, big, around bool, count int) (detailPos, detailPos, bool) {
	p, count = clampDetailPos(lines, p), max(1, count)
	kind := wordClass(kindAt(lines, p), big)
	if kind == kindEOF {
		return p, p, false
	}
	start := p
	if kind == kindSpace {
		start = runEdge(lines, p, -1, false, kindSpace)
	} else {
		start = wordBack(lines, detailPos{p.line, p.col + 1}, big)
		if wordClass(kindAt(lines, start), big) != kind {
			start = p
		}
	}
	end := start
	for i := range count {
		curKind := wordClass(kindAt(lines, end), big)
		if curKind == kindEOF {
			break
		}
		end = skipWhile(lines, end, 1, func(k detailKind) bool { return wordClass(k, big) == curKind })
		if around {
			if curKind != kindSpace {
				end = skipWhile(lines, end, 1, func(k detailKind) bool { return k == kindSpace })
			} else if nextKind := wordClass(kindAt(lines, end), big); nextKind != kindSpace && nextKind != kindEOF {
				end = skipWhile(lines, end, 1, func(k detailKind) bool { return wordClass(k, big) == nextKind })
			} else if back, ok := stepPos(lines, start, -1); ok {
				if prevKind := wordClass(kindAt(lines, back), big); prevKind != kindSpace {
					start = runEdge(lines, back, -1, big, prevKind)
				}
			}
		}
		if i < count-1 && kindAt(lines, end) == kindEOF {
			break
		}
	}
	return start, end, compareDetailPos(start, end) < 0
}

func quoteRange(line string, col int, quote rune, around bool, count int) (int, int, bool) {
	runes := []rune(line)
	col, count = min(max(col, 0), len(runes)), max(1, count)
	var idxs []int
	for i, r := range runes {
		if r == quote {
			idxs = append(idxs, i)
		}
	}
	if len(idxs) < 2 {
		return 0, 0, false
	}
	pair := -1
	for i := 0; i+1 < len(idxs); i += 2 {
		if col >= idxs[i] && col <= idxs[i+1] {
			pair = i
			break
		}
	}
	if pair < 0 {
		for i := 0; i+1 < len(idxs); i += 2 {
			if idxs[i] >= col {
				pair = i
				break
			}
		}
	}
	lastPair := (len(idxs)/2 - 1) * 2
	if pair < 0 {
		pair = lastPair
	}
	last := min(pair+(count-1)*2, lastPair)
	left, right := idxs[pair], idxs[last+1]
	if around {
		return left, right + 1, true
	}
	if left+1 >= right {
		return 0, 0, false
	}
	return left + 1, right, true
}
