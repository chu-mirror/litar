package litar

import (
	"cmp"
	"fmt"
	"slices"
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

func LiteralInScope(na *nodeAnalysis, scopeMod ModulePath, ref ChunkRef) (string, error) {
	if err := na.check(); err != nil {
		return "", err
	}
	got, err := na.matchingBlocksInScope(scopeMod, ref)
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

func EffectiveInScope(na *nodeAnalysis, scopeMod ModulePath, ref ChunkRef) (string, error) {
	if err := na.check(); err != nil {
		return "", err
	}
	got, ok, err := na.effectiveBlocksInScope(scopeMod, ref)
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

func DependInScope(na *nodeAnalysis, scopeMod ModulePath, query ChunkRef) (string, error) {
	if err := na.check(); err != nil {
		return "", err
	}
	return FormatBlocks(na.dependentBlocksInScope(scopeMod, query)), nil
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

func ReferInScope(na *nodeAnalysis, scopeMod ModulePath, item Item) (string, error) {
	if err := na.check(); err != nil {
		return "", err
	}
	return FormatBlocks(na.referBlocksInScope(scopeMod, item)), nil
}

func compareModulePaths(a, b ModulePath) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if c := cmp.Compare(a[i], b[i]); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(a), len(b))
}

func compareItems(a, b Item) int {
	if c := compareModulePaths(a.Module, b.Module); c != 0 {
		return c
	}
	return cmp.Compare(a.Name, b.Name)
}

func ListInScope(na *nodeAnalysis, scopeMod ModulePath, kind string) (string, error) {
	if err := na.check(); err != nil {
		return "", err
	}
	s := na.scopeFor(scopeMod)
	switch kind {
	case "modules":
		seen := map[string]ModulePath{}
		addPrefixes := func(mod ModulePath) {
			for i := 1; i <= len(mod); i++ {
				pre := copyModule(mod[:i])
				seen[moduleKey(pre)] = pre
			}
		}
		for i, b := range na.chain {
			if na.isOverridden(i) {
				continue
			}
			addPrefixes(b.Module())
			addPrefixes(b.Ref.Module)
		}
		for _, m := range na.mappings {
			addPrefixes(m.Module)
		}
		var mods []ModulePath
		for _, m := range seen {
			if len(m) > len(scopeMod) && modulesEqual(m[:len(scopeMod)], scopeMod) {
				mods = append(mods, m)
			}
		}
		slices.SortFunc(mods, compareModulePaths)
		rows := make([]namedLine, len(mods))
		for i, m := range mods {
			rows[i] = namedLine{
				name: formatModule(m),
				desc: na.meta[moduleKey(m)].Description,
			}
		}
		return formatNamed(rows), nil
	case "chunks":
		chunks := make([]BaseChunk, 0, len(s.baseChunks))
		for _, bc := range s.baseChunks {
			chunks = append(chunks, bc)
		}
		slices.SortFunc(chunks, compareBaseChunks)
		rows := make([]namedLine, len(chunks))
		for i, bc := range chunks {
			rows[i] = namedLine{name: bc.String()}
		}
		return formatNamed(rows), nil
	case "blocks":
		idxs := na.moduleBlockIndices(scopeMod, false)
		got := make([]Block, len(idxs))
		for i, idx := range idxs {
			got[i] = na.chain[idx]
		}
		return FormatBlocks(got), nil
	case "files":
		files := append([]scopeFile(nil), s.files...)
		slices.SortFunc(files, func(a, b scopeFile) int {
			return cmp.Compare(a.path, b.path)
		})
		rows := make([]namedLine, len(files))
		for i, sf := range files {
			name := sf.path
			if sf.isDir() {
				name += "/"
			}
			rows[i] = namedLine{name: name}
		}
		return formatNamed(rows), nil
	case "items":
		items := make([]Item, 0, len(s.definedItems))
		for _, it := range s.definedItems {
			items = append(items, it)
		}
		slices.SortFunc(items, compareItems)
		rows := make([]namedLine, len(items))
		for i, it := range items {
			rows[i] = namedLine{name: formatItem(it)}
		}
		return formatNamed(rows), nil
	default:
		return "", fmt.Errorf("unknown list kind '%s' (expected modules, chunks, blocks, files, or items)", kind)
	}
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
