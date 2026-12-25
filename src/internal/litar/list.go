package litar

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

type namedLine struct {
	name string
	desc string
}

func Literal(blocks []Block, ref ChunkRef) (string, error) {
	got, err := analyzeNode(blocks, nil).matchingBlocks(ref)
	if err != nil {
		return "", err
	}
	if len(got) == 0 {
		return "", fmt.Errorf("chunk '%s' is not defined", ref.String())
	}
	return FormatBlocks(got), nil
}

func Effective(blocks []Block, ref ChunkRef) (string, error) {
	got, ok, err := analyzeNode(blocks, nil).effectiveBlocks(ref)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("chunk '%s' is not defined", ref.String())
	}
	return FormatBlocks(got), nil
}

func blockDependsWith(na *nodeAnalysis, idx int, qRC resolvedChunk) bool {
	return na.blockDepends(idx, qRC)
}

func Depend(blocks []Block, query ChunkRef) string {
	return FormatBlocks(analyzeNode(blocks, nil).dependentBlocks(query))
}

func Refer(blocks []Block, item Item) string {
	var got []Block
	for _, b := range blocks {
		if carries(b.Items, item) {
			got = append(got, b)
		}
	}
	return FormatBlocks(got)
}

func carries(items []Item, it Item) bool {
	for _, x := range items {
		if sameItem(x, it) {
			return true
		}
	}
	return false
}

func referred(b Block) []Item {
	var out []Item
	for _, it := range b.Items {
		if !carries(b.Defines, it) {
			out = append(out, it)
		}
	}
	return out
}

func moduleSeen(seen []ModulePath, m ModulePath) bool {
	for _, s := range seen {
		if modulesEqual(s, m) {
			return true
		}
	}
	return false
}

func Modules(blocks []Block, parent ModulePath, meta map[string]moduleMeta) string {
	var seen []ModulePath
	addPrefixes := func(mod ModulePath) {
		for i := 1; i <= len(mod); i++ {
			pre := mod[:i]
			if !moduleSeen(seen, pre) {
				seen = append(seen, copyModule(pre))
			}
		}
	}
	for _, b := range blocks {
		addPrefixes(b.Module())
		addPrefixes(b.Ref.Module)
	}
	var rows []namedLine
	for _, m := range seen {
		if len(m) <= len(parent) || !modulesEqual(m[:len(parent)], parent) {
			continue
		}
		line := formatModule(m)
		var desc string
		if meta != nil {
			desc = meta[moduleKey(m)].Description
		}
		rows = append(rows, namedLine{line, desc})
	}
	return formatNamed(rows)
}

func Chunks(blocks []Block, mod ModulePath) string {
	seen := map[Name]bool{}
	var rows []namedLine
	add := func(m ModulePath, name Name) {
		if name == "" || !modulesEqual(m, mod) || seen[name] {
			return
		}
		seen[name] = true
		rows = append(rows, namedLine{name: string(name)})
	}
	for _, b := range blocks {
		if b.isMeta() {
			continue
		}
		add(b.Ref.Module, b.Ref.Chunk)
		for _, pt := range b.Parts {
			if pt.Ref != nil && pt.Ref.Declare {
				add(pt.Ref.Module, pt.Ref.Chunk)
			}
		}
	}
	return formatNamed(rows)
}

func Items(blocks []Block, mod ModulePath) string {
	seen := map[string]bool{}
	var rows []namedLine
	for _, b := range blocks {
		for _, it := range b.Items {
			if !modulesEqual(it.Module, mod) {
				continue
			}
			line := formatItem(it)
			if seen[line] {
				continue
			}
			seen[line] = true
			rows = append(rows, namedLine{name: line})
		}
	}
	return formatNamed(rows)
}

func formatNamed(rows []namedLine) string {
	const tabWidth = 8
	col := 0
	width := 0
	for _, row := range rows {
		if row.desc == "" {
			continue
		}
		if n := utf8.RuneCountInString(row.name) + 1; n > width {
			width = n
		}
	}
	if width > 0 {
		col = (width/tabWidth + 1) * tabWidth
	}
	lines := make([]string, len(rows))
	for i, row := range rows {
		if row.desc == "" {
			lines[i] = row.name
			continue
		}
		lines[i] = row.name + ":" + tabPad(utf8.RuneCountInString(row.name)+1, col, tabWidth) + row.desc
	}
	return joinLines(lines)
}

func tabPad(from, col, tabWidth int) string {
	var b strings.Builder
	pos := from
	for pos < col {
		b.WriteByte('\t')
		pos += tabWidth - pos%tabWidth
	}
	return b.String()
}
