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

func resolveBlockHeaderForList(na *nodeAnalysis, idx int) []Label {
	b := na.chain[idx]
	if len(b.Ref.Labels) == 0 {
		return nil
	}
	if idx < len(na.blocks) && len(na.blocks[idx].headerChain) > 0 {
		return na.blocks[idx].headerChain
	}
	s := na.scopeFor(b.Module())
	if h, _, ok := s.resolveHeader(b.Ref); ok {
		return h
	}
	if len(b.Ref.Labels) >= 2 {
		tailRef := ChunkRef{
			Labels: b.Ref.Labels[len(b.Ref.Labels)-1:],
			Module: b.Ref.Module,
			Chunk:  b.Ref.Chunk,
		}
		if tChain, _, ok := s.resolveRef(tailRef); ok {
			combined := append(copyChain(b.Ref.Labels[:len(b.Ref.Labels)-1]), tChain...)
			if !hasDuplicateLabel(combined) {
				return combined
			}
		}
	}
	return b.Ref.Labels
}

func matchingBlocksWith(na *nodeAnalysis, ref ChunkRef) ([]Block, error) {
	rc, err := na.resolveQueryChain(ref)
	if err != nil {
		return nil, err
	}
	var out []Block
	for i, b := range na.chain {
		if !baseChunksEqual(b.Ref.base(), rc.base) {
			continue
		}
		if b.IsFile && len(rc.chain) > 0 {
			continue
		}
		h := resolveBlockHeaderForList(na, i)
		if isChainSuffix(h, rc.chain) {
			out = append(out, b)
		}
	}
	return out, nil
}

func matchingBlocks(blocks []Block, ref ChunkRef) ([]Block, error) {
	return matchingBlocksWith(analyzeNode(blocks, nil), ref)
}

func effectiveBlocksWith(na *nodeAnalysis, ref ChunkRef) ([]Block, bool, error) {
	matched, err := matchingBlocksWith(na, ref)
	if err != nil {
		return nil, false, err
	}
	if len(matched) == 0 {
		return nil, false, nil
	}
	var eff []Block
	for _, b := range matched {
		if b.Op == OpSet {
			eff = []Block{b}
		} else {
			eff = append(eff, b)
		}
	}
	return eff, true, nil
}

func effectiveBlocks(blocks []Block, ref ChunkRef) ([]Block, bool, error) {
	return effectiveBlocksWith(analyzeNode(blocks, nil), ref)
}

func Literal(blocks []Block, ref ChunkRef) (string, error) {
	got, err := matchingBlocks(blocks, ref)
	if err != nil {
		return "", err
	}
	if len(got) == 0 {
		return "", fmt.Errorf("chunk '%s' is not defined", ref.String())
	}
	return FormatBlocks(got), nil
}

func Effective(blocks []Block, ref ChunkRef) (string, error) {
	got, ok, err := effectiveBlocks(blocks, ref)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("chunk '%s' is not defined", ref.String())
	}
	return FormatBlocks(got), nil
}

func blockDependsWith(na *nodeAnalysis, idx int, qRC resolvedChunk) bool {
	b := na.chain[idx]
	if b.Ref.Chunk == ".meta" && !b.IsFile {
		return false
	}
	s := na.scopeFor(b.Module())
	h := resolveBlockHeaderForList(na, idx)

	resolveUse := func(u ChunkRef) []Label {
		if ch, _, ok := s.resolveRef(u); ok {
			return ch
		}
		return u.Labels
	}

	checkFilter := func(fRef ChunkRef) bool {
		if !baseChunksEqual(fRef.base(), qRC.base) {
			return false
		}
		fChain := resolveUse(fRef)
		return isChainSuffix(qRC.chain, fChain)
	}

	for _, pt := range b.Parts {
		if pt.Ref == nil {
			continue
		}
		if pt.Ref.Chunk != "" && baseChunksEqual(pt.Ref.base(), qRC.base) {
			sChain := resolveUse(pt.Ref.ChunkRef)
			if isChainSuffix(qRC.chain, sChain) {
				return true
			}
			open := !b.IsFile && !pt.Ref.NoPropagate
			if open && isChainSuffix(sChain, qRC.chain) {
				rNeeded := qRC.chain[:len(qRC.chain)-len(sChain)]
				neededOnB := append(copyChain(rNeeded), h...)
				if !hasDuplicateLabel(neededOnB) {
					ok := true
					if len(neededOnB) > 0 {
						if ent := s.chains[lbKey(neededOnB[0], b.Ref.base())]; ent != nil && !ent.conflict {
							ok = isChainSuffix(h, ent.chain) && chainsEqual(ent.chain[:len(ent.chain)-len(h)], rNeeded)
						}
					}
					if ok {
						return true
					}
				}
			}
		}
		for _, f := range pt.Ref.Filters {
			if checkFilter(f.Ref) {
				return true
			}
		}
	}
	for _, f := range b.Filters {
		if checkFilter(f.Ref) {
			return true
		}
	}
	return false
}

func Depend(blocks []Block, query ChunkRef) string {
	na := analyzeNode(blocks, nil)
	qRC, err := na.resolveQueryChain(query)
	if err != nil {
		qRC = resolvedChunk{chain: query.Labels, base: query.base()}
	}
	var got []Block
	for i, b := range blocks {
		if blockDependsWith(na, i, qRC) {
			got = append(got, b)
		}
	}
	return FormatBlocks(got)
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
		if !b.IsFile && b.Ref.Chunk == ".meta" {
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
