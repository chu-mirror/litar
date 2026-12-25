package litar

import (
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const (
	spanHeader     spanRole = iota // the qualified name of a @< block header
	spanRef                        // a reference in content
	spanFilter                     // a filter of a pipeline
	spanFileHeader                 // the [module@/]path of a @[ or @( file header
	spanViewPath                   // a path operand of @+ or @- in a filter view
	spanItemDef                    // an item name after @?
	spanItemRef                    // a [module@/]item reference after @~
)

type spanRole int

type nameSpan struct {
	start, end int
	role       spanRole
	ref        ChunkRef
	name       Name
	item       Item
	rawText    string
}

type spanScanner struct {
	p        parser
	blockMod ModulePath
	spans    []nameSpan
}

type renaming struct {
	module bool
	items  bool
	// The module path; a chunk or an item has its own name last.
	from, to []Name
}

type fileMove struct {
	mod       ModulePath
	hasMod    bool
	from, to  string
	dir       bool
	exported  bool
	ambiguous bool
	modExp    map[string]bool
}

type fileMoves []fileMove

type ownFile struct {
	mod      ModulePath
	path     string
	exported bool
}

type foreignFile struct {
	mod   ModulePath
	path  string
	isDir bool
	where string
}

type fileIndex struct {
	own    []ownFile
	other  []foreignFile
	modExp map[string]bool
}

func (s *spanScanner) header() error {
	p := &s.p
	if len(p.src) < 2 {
		return p.fail("unterminated block")
	}
	file := p.src[1] != '<'
	p.i = 2
	start := p.i
	if !file {
		ref, _, n, err := p.parseQName(qOpt{})
		if err != nil {
			return err
		}
		if len(ref.Labels) > 0 {
			s.blockMod = ref.Labels[0].Module
		} else {
			s.blockMod = ref.Module
		}
		s.spans = append(s.spans, nameSpan{
			start:   start,
			end:     p.i,
			role:    spanHeader,
			ref:     ref,
			rawText: string(p.src[start:p.i]),
		})
		p.i += n
		return nil
	}
	rawMod, _, explicitMod, filePath, _, n, err := p.parseModSeg(qOpt{fileName: true})
	if err != nil {
		return err
	}
	s.blockMod = rawMod
	s.spans = append(s.spans, nameSpan{
		start:   start,
		end:     p.i,
		role:    spanFileHeader,
		ref:     ChunkRef{Module: rawMod, ExplicitMod: explicitMod, Chunk: filePath},
		name:    filePath,
		rawText: string(p.src[start:p.i]),
	})
	p.i += n
	return nil
}

func (s *spanScanner) body() error {
	p := &s.p
	for p.i < len(p.src) {
		kind, n, ok := p.atControl()
		if !ok {
			p.i++
			continue
		}
		if n == 2 && kind == '@' {
			p.i += 2
			continue
		}
		if _, end := isEndControl(kind, n); end {
			return nil
		}
		switch {
		case n == 2 && kind == '<':
			p.i += n
			if err := s.reference(); err != nil {
				return err
			}
		case n == 2 && (kind == '`' || kind == '!'):
			p.i += n
			kNext, nNext, okNext := p.atControl()
			if !okNext || nNext != 2 || kNext != '<' {
				return nil
			}
			p.i += nNext
			if err := s.reference(); err != nil {
				return err
			}
		case n == 2 && kind == '|':
			p.i += n
			if err := s.filters(); err != nil {
				return err
			}
		case n == 2 && (kind == '~' || kind == '?'):
			p.i += n
			return s.items(kind)
		default:
			return nil
		}
	}
	return nil
}

func (s *spanScanner) reference() error {
	p := &s.p
	start := p.i
	ref, kind, n, err := p.parseQName(qOpt{
		dotOK:          true,
		inBodyOrFilter: true,
		blockMod:       s.blockMod,
	})
	if err != nil {
		return err
	}
	if ref.Chunk != "" {
		s.spans = append(s.spans, nameSpan{
			start:   start,
			end:     p.i,
			role:    spanRef,
			ref:     ref,
			rawText: string(p.src[start:p.i]),
		})
	}
	if kind == '|' && n == 2 {
		p.i += n
		if err := s.filters(); err != nil {
			return err
		}
	}
	p.i += 2
	return nil
}

func (s *spanScanner) filters() error {
	p := &s.p
	for {
		start := p.i
		ref, kind, n, err := p.parseQName(qOpt{
			dotOK:          true,
			inBodyOrFilter: true,
			blockMod:       s.blockMod,
		})
		if err != nil {
			return err
		}
		s.spans = append(s.spans, nameSpan{
			start:   start,
			end:     p.i,
			role:    spanFilter,
			ref:     ref,
			rawText: string(p.src[start:p.i]),
		})
		for isViewOp(kind, n) {
			p.i += n
			start = p.i
			var name Name
			if name, kind, n, err = p.readName(false); err != nil {
				return err
			}
			if name != "/" {
				s.spans = append(s.spans, nameSpan{
					start:   start,
					end:     p.i,
					role:    spanViewPath,
					name:    name,
					rawText: string(p.src[start:p.i]),
				})
			}
		}
		if kind != '|' || n != 2 {
			return nil
		}
		p.i += n
	}
}

func (s *spanScanner) items(mark byte) error {
	p := &s.p
	for {
		start := p.i
		var (
			kind byte
			n    int
			err  error
		)
		if mark == '?' {
			var name Name
			name, kind, n, err = p.readName(false)
			if err != nil {
				return err
			}
			s.spans = append(s.spans, nameSpan{
				start:   start,
				end:     p.i,
				role:    spanItemDef,
				item:    Item{Module: copyModule(s.blockMod), Name: name},
				rawText: string(p.src[start:p.i]),
			})
		} else {
			rawMod, leadingRoot, explicitMod, name, k2, n2, err2 := p.parseModSeg(qOpt{dotOK: true})
			if err2 != nil {
				return err2
			}
			kind, n = k2, n2
			var itemMod ModulePath
			if explicitMod {
				itemMod, err = resolveRelModule(s.blockMod, rawMod, leadingRoot)
				if err != nil {
					return err
				}
			}
			s.spans = append(s.spans, nameSpan{
				start:   start,
				end:     p.i,
				role:    spanItemRef,
				item:    Item{Module: itemMod, ExplicitMod: explicitMod, Name: name},
				rawText: string(p.src[start:p.i]),
			})
		}
		if (kind != '~' && kind != '?') || n != 2 {
			return nil
		}
		p.i += n
		mark = kind
	}
}

func (w *World) subtree(n *Node) []*Node {
	root := nodePath(*n)
	var nodes []*Node
	for i := w.localAt; i < len(w.Nodes); i++ {
		if hasPathPrefix(nodePath(w.Nodes[i]), root) {
			nodes = append(nodes, &w.Nodes[i])
		}
	}
	return nodes
}

func (w *World) rewriteNodes(nodes []*Node, edit func(Block, nameSpan) (string, bool)) error {
	type pending struct {
		n    *Node
		data []byte
		arch *Archive
	}
	var all []pending
	ownByPath := map[string][]Block{}
	for _, n := range nodes {
		var b strings.Builder
		for _, bl := range n.Own {
			raw, err := rewriteRaw(bl, edit)
			if err != nil {
				return err
			}
			b.WriteString(bl.Comment)
			b.WriteString(raw)
		}
		b.WriteString(n.Trailing)
		arch, err := ParseArchive([]byte(b.String()), n.Archive)
		if err != nil {
			return err
		}
		var base []Block
		if len(n.Base) > 0 {
			if rev, aerr := w.ancestry(formatNodePath(n.Base)); aerr == nil {
				for idx := len(rev) - 1; idx >= 0; idx-- {
					p := formatNodePath(nodePath(*rev[idx]))
					if updated, ok := ownByPath[p]; ok {
						base = append(base, updated...)
					} else {
						base = append(base, rev[idx].Own...)
					}
				}
			}
		}
		renamed := *n
		renamed.Own, renamed.Trailing = arch.Blocks, arch.Trailing
		data, arch, err := compactOwn(base, &renamed)
		if err != nil {
			return err
		}
		ownByPath[formatNodePath(nodePath(*n))] = arch.Blocks
		all = append(all, pending{n: n, data: data, arch: arch})
	}
	for _, p := range all {
		if err := writeFileKeepMode(p.n.Archive, p.data); err != nil {
			return fmt.Errorf("could not write '%s'", p.n.Archive)
		}
		p.n.Own = p.arch.Blocks
		p.n.Trailing = p.arch.Trailing
	}
	return nil
}

func (r renaming) applyModule(mod ModulePath) (ModulePath, bool) {
	if r.items || !r.module || len(mod) < len(r.from) || !namePrefix(mod, r.from) {
		return mod, false
	}
	out := make(ModulePath, 0, len(r.to)+len(mod)-len(r.from))
	out = append(out, r.to...)
	out = append(out, mod[len(r.from):]...)
	return out, true
}

func (r renaming) applyRef(ref ChunkRef) (ChunkRef, bool) {
	if r.items {
		return ref, false
	}
	changed := false
	out := ChunkRef{
		Labels:      copyChain(ref.Labels),
		Module:      copyModule(ref.Module),
		ExplicitMod: ref.ExplicitMod,
		Chunk:       ref.Chunk,
	}
	if r.module {
		for i := range out.Labels {
			if m, ok := r.applyModule(out.Labels[i].Module); ok {
				out.Labels[i].Module = m
				changed = true
			}
		}
		if m, ok := r.applyModule(out.Module); ok {
			out.Module = m
			changed = true
		}
		return out, changed
	}
	full := refPath(ref)
	if len(full) == len(r.from) && namePrefix(full, r.from) {
		out.Module = copyModule(ModulePath(r.to[:len(r.to)-1]))
		out.Chunk = r.to[len(r.to)-1]
		return out, true
	}
	return ref, false
}

func (r renaming) newBlockMod(bl Block) ModulePath {
	m := bl.Module()
	if next, ok := r.applyModule(m); ok {
		return next
	}
	if !r.items && !r.module && len(bl.Ref.Labels) == 0 {
		if to, ok := r.applyRef(bl.Ref); ok {
			return to.Module
		}
	}
	return m
}

func (r renaming) edit(bl Block, sp nameSpan) (string, bool) {
	newMod := r.newBlockMod(bl)
	oldMod := bl.Module()
	blockModChanged := !modulesEqual(newMod, oldMod)

	switch sp.role {
	case spanHeader:
		if to, ok := r.applyRef(sp.ref); ok {
			return encodeRefInContext(to, false, nil), true
		}
	case spanFileHeader:
		if !r.items && r.module {
			if m, ok := r.applyModule(sp.ref.Module); ok {
				return encodeFileHeader(m, sp.name), true
			}
		}
	case spanRef, spanFilter:
		to, moved := r.applyRef(sp.ref)
		if !moved && !blockModChanged {
			return "", false
		}
		// Keep a relative reference written with ./ or ../ untouched if it still resolves to the exact same target and labels.
		if relMod, wasRel := rawUsesRelativeChunkMod(sp.rawText); wasRel && rawLabelsIndependentOfBlockMod(sp.rawText) {
			if resolved, err := resolveRelModule(newMod, relMod, false); err == nil {
				labelsUnchanged := len(to.Labels) == len(sp.ref.Labels)
				for i := range to.Labels {
					if !labelsEqual(to.Labels[i], sp.ref.Labels[i]) {
						labelsUnchanged = false
						break
					}
				}
				if labelsUnchanged && to.Chunk == sp.ref.Chunk && modulesEqual(resolved, to.Module) {
					return "", false
				}
			}
		}
		// If neither target moved nor any relative/omitted label module depends on blockMod, leave untouched.
		if !moved && !strings.Contains(sp.rawText, ".") && rawLabelsIndependentOfBlockMod(sp.rawText) {
			return "", false
		}
		return encodeRefInContext(to, true, newMod), true
	case spanItemDef:
		if r.items && !r.module {
			full := append(append([]Name{}, sp.item.Module...), sp.item.Name)
			if len(full) == len(r.from) && namePrefix(full, r.from) {
				return encodeName(r.to[len(r.to)-1]), true
			}
		}
	case spanItemRef:
		to, moved := r.applyItem(sp.item)
		if !moved && !blockModChanged {
			return "", false
		}
		if !moved && !strings.Contains(sp.rawText, ".") {
			return "", false
		}
		return encodeItem(to), true
	}
	return "", false
}

func (r renaming) what() string {
	switch {
	case r.items && r.module:
		return "domain"
	case r.items:
		return "item"
	case r.module:
		return "module"
	}
	return "chunk"
}

func (r renaming) moves(bl Block) bool {
	if !bl.IsFile && bl.Ref.Chunk == ".meta" {
		if r.module && !r.items {
			_, ok := r.applyModule(bl.Ref.Module)
			return ok
		}
		return false
	}
	_, ok := r.applyRef(bl.Ref)
	return ok
}

func (r renaming) validate() error {
	if len(r.from) == 0 || len(r.to) == 0 {
		return fmt.Errorf("empty name")
	}
	if !r.items && !r.module {
		if r.from[len(r.from)-1] == ".meta" {
			return fmt.Errorf("'%s' is reserved", formatModule(ModulePath(r.from)))
		}
		if r.to[len(r.to)-1] == ".meta" {
			return fmt.Errorf("'%s' is reserved", formatModule(ModulePath(r.to)))
		}
	}
	return nil
}

func (r renaming) applyItem(it Item) (Item, bool) {
	if !r.items {
		if r.module {
			if m, ok := r.applyModule(it.Module); ok {
				return Item{Module: m, ExplicitMod: len(m) > 0, Name: it.Name}, true
			}
		}
		return it, false
	}
	full := append(append([]Name{}, it.Module...), it.Name)
	exact := len(full) == len(r.from) && !r.module
	below := r.module && len(full) > len(r.from)
	if !(exact || below) || !namePrefix(full, r.from) {
		return it, false
	}
	next := append(append([]Name{}, r.to...), full[len(r.from):]...)
	return Item{
		Module:      copyModule(ModulePath(next[:len(next)-1])),
		ExplicitMod: len(next) > 1,
		Name:        next[len(next)-1],
	}, true
}

func (w *World) baseChunks(n *Node, r renaming, taken map[string]bool) error {
	rev, err := w.ancestry(formatNodePath(nodePath(*n)))
	if err != nil {
		return err
	}
	for _, base := range rev[1:] {
		for _, bl := range base.Own {
			if r.moves(bl) {
				return fmt.Errorf("%s '%s' is defined in node '%s'", r.what(), formatModule(ModulePath(r.from)), base.Name)
			}
			if _, ok := r.applyRef(bl.Ref); ok || len(r.refs(bl)) > 0 || r.carried(bl) {
				return fmt.Errorf("%s '%s' is referenced in node '%s'", r.what(), formatModule(ModulePath(r.from)), base.Name)
			}
			if bl.IsFile || bl.Ref.Chunk != ".meta" {
				taken[bl.Ref.base().key()] = true
			}
		}
	}
	return nil
}

func (w *World) checkRename(n *Node, r renaming) error {
	if err := r.validate(); err != nil {
		return err
	}
	if r.items {
		return w.checkItems(n, r)
	}
	name := formatModule(ModulePath(r.from))
	taken := map[string]bool{}
	if err := w.baseChunks(n, r, taken); err != nil {
		return err
	}
	var moved []ChunkRef
	found := false
	noteRef := func(sub *Node, orig ChunkRef) {
		if to, ok := r.applyRef(orig); ok {
			found = found || sub == n
			if to.Chunk != ".meta" && !baseChunksEqual(to.base(), orig.base()) {
				moved = append(moved, to)
			}
		}
	}
	for _, sub := range w.subtree(n) {
		if r.module {
			for _, m := range sub.Mappings {
				if _, ok := r.applyModule(m.Module); ok {
					found = found || sub == n
				}
			}
		}
		for _, bl := range sub.Own {
			if to, ok := r.applyRef(bl.Ref); ok {
				if bl.IsFile && !r.module {
					return fmt.Errorf("'%s' is a file", name)
				}
				found = found || sub == n
				if (bl.IsFile || bl.Ref.Chunk != ".meta") && !baseChunksEqual(to.base(), bl.Ref.base()) {
					moved = append(moved, to)
				} else if bl.IsFile || bl.Ref.Chunk != ".meta" {
					taken[bl.Ref.base().key()] = true
				}
			} else if bl.IsFile || bl.Ref.Chunk != ".meta" {
				taken[bl.Ref.base().key()] = true
			}
			for _, part := range bl.Parts {
				if part.Ref == nil {
					continue
				}
				if part.Ref.Chunk != "" {
					noteRef(sub, part.Ref.ChunkRef)
				}
				for _, f := range part.Ref.Filters {
					noteRef(sub, f.Ref)
				}
			}
			for _, f := range bl.Filters {
				noteRef(sub, f.Ref)
			}
		}
	}
	if !found {
		return fmt.Errorf("unknown %s '%s'", r.what(), name)
	}
	for _, to := range moved {
		if taken[to.base().key()] {
			return fmt.Errorf("chunk '%s' already exists", to.base())
		}
	}
	return nil
}

func (w *World) Rename(nodeName string, r renaming) error {
	n, err := w.requireLocal(nodeName)
	if err != nil {
		return err
	}
	if err := w.checkRename(n, r); err != nil {
		return err
	}
	nodes := w.subtree(n)
	if err := w.rewriteNodes(nodes, r.edit); err != nil {
		return err
	}
	if !r.items && r.module {
		changedMaps := false
		for _, sub := range nodes {
			for i := range sub.Mappings {
				if m, ok := r.applyModule(sub.Mappings[i].Module); ok {
					sub.Mappings[i].Module = m
					spec := formatMappingPath(m, sub.Mappings[i].RelPath, sub.Mappings[i].TrailingSlash)
					sub.Mappings[i].PathSpec = spec
					changedMaps = true
				}
			}
		}
		if changedMaps {
			if err := w.save(); err != nil {
				return fmt.Errorf("could not write '%s'", w.Composer)
			}
		}
	}
	return nil
}

func (m fileMove) apply(p string) (string, bool) {
	if p == m.from {
		return m.to, true
	}
	if m.dir && strings.HasPrefix(p, m.from+"/") {
		return m.to + p[len(m.from):], true
	}
	return p, false
}

func (ms fileMoves) apply(p string) (string, bool) {
	for _, m := range ms {
		if to, ok := m.apply(p); ok {
			return to, true
		}
	}
	return p, false
}

func (ms fileMoves) matchesBlock(mod ModulePath, p string) bool {
	for _, m := range ms {
		if m.hasMod && !modulesEqual(m.mod, mod) {
			continue
		}
		if _, ok := m.apply(p); ok {
			return true
		}
	}
	return false
}

func (ms fileMoves) edit(bl Block, sp nameSpan) (string, bool) {
	switch sp.role {
	case spanFileHeader:
		for _, m := range ms {
			if m.hasMod && !modulesEqual(m.mod, sp.ref.Module) {
				continue
			}
			if to, ok := m.apply(string(sp.name)); ok {
				return encodeFileHeader(sp.ref.Module, Name(to)), true
			}
		}
	case spanViewPath:
		for _, m := range ms {
			if m.ambiguous && m.hasMod && !inScope(m.mod, m.exported, bl.Module(), m.modExp) {
				continue
			}
			if to, ok := m.apply(string(sp.name)); ok {
				return encodeName(Name(to)), true
			}
		}
	}
	return "", false
}

func (w *World) indexFiles(n *Node) (fileIndex, error) {
	ix := fileIndex{}
	rev, err := w.ancestry(formatNodePath(nodePath(*n)))
	if err != nil {
		return ix, err
	}
	var full []Block
	for i := len(rev) - 1; i >= 0; i-- {
		full = append(full, rev[i].Own...)
	}
	_, modExp, _, _ := extractModuleMeta(full)
	ix.modExp = modExp

	ownIdx := map[string]int{}
	for i, node := range rev {
		for _, m := range node.Mappings {
			ix.other = append(ix.other, foreignFile{
				mod:   copyModule(m.Module),
				path:  m.RelPath,
				isDir: m.TrailingSlash,
				where: "a mapping",
			})
		}
		for _, bl := range node.Own {
			switch {
			case !bl.IsFile:
			case i == 0:
				k := mappingKey(bl.Ref.Module, string(bl.Path))
				entry := ownFile{mod: copyModule(bl.Ref.Module), path: string(bl.Path), exported: bl.Exported}
				if pos, ok := ownIdx[k]; ok {
					ix.own[pos] = entry
				} else {
					ownIdx[k] = len(ix.own)
					ix.own = append(ix.own, entry)
				}
			default:
				ix.other = append(ix.other, foreignFile{
					mod:   copyModule(bl.Ref.Module),
					path:  string(bl.Path),
					where: fmt.Sprintf("node '%s'", node.Name),
				})
			}
		}
	}
	return ix, nil
}

func (ix fileIndex) under(mod ModulePath, hasMod bool, p string) []ownFile {
	var files []ownFile
	for _, f := range ix.own {
		if hasMod && !modulesEqual(f.mod, mod) {
			continue
		}
		if f.path == p || strings.HasPrefix(f.path, p+"/") {
			files = append(files, f)
		}
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].path != files[j].path {
			return files[i].path < files[j].path
		}
		return moduleKey(files[i].mod) < moduleKey(files[j].mod)
	})
	return files
}

func (ix fileIndex) foreign(mod ModulePath, hasMod bool, p string) (string, bool) {
	sorted := append([]foreignFile(nil), ix.other...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].path != sorted[j].path {
			return sorted[i].path < sorted[j].path
		}
		return moduleKey(sorted[i].mod) < moduleKey(sorted[j].mod)
	})
	for _, o := range sorted {
		if hasMod && !modulesEqual(o.mod, mod) {
			continue
		}
		inside := o.isDir && strings.HasPrefix(p, o.path+"/")
		if o.path == p || strings.HasPrefix(o.path, p+"/") || inside {
			return o.where, true
		}
	}
	return "", false
}

func (ix fileIndex) isDir(mod ModulePath, hasMod bool, p string) bool {
	for _, f := range ix.own {
		if hasMod && !modulesEqual(f.mod, mod) {
			continue
		}
		if strings.HasPrefix(f.path, p+"/") {
			return true
		}
	}
	for _, o := range ix.other {
		if hasMod && !modulesEqual(o.mod, mod) {
			continue
		}
		if strings.HasPrefix(o.path, p+"/") {
			return true
		}
	}
	return false
}

func (ix fileIndex) ownHas(mod ModulePath, p string) bool {
	for _, f := range ix.own {
		if f.path == p && modulesEqual(f.mod, mod) {
			return true
		}
	}
	return false
}

func (ix fileIndex) hasOtherModAt(mod ModulePath, p string, dir bool) bool {
	match := func(q string) bool {
		return q == p || (dir && strings.HasPrefix(q, p+"/"))
	}
	for _, f := range ix.own {
		if !modulesEqual(f.mod, mod) && match(f.path) {
			return true
		}
	}
	for _, o := range ix.other {
		if !modulesEqual(o.mod, mod) && match(o.path) {
			return true
		}
	}
	return false
}

func (ix fileIndex) source(arg string) (mod ModulePath, hasMod bool, p string, files []ownFile, dir bool, err error) {
	mod, hasMod, p, _, err = parseFileOpArg(arg)
	if err != nil {
		return nil, false, "", nil, false, err
	}
	if where, ok := ix.foreign(mod, hasMod, p); ok {
		return nil, false, "", nil, false, fmt.Errorf("'%s' comes from %s", p, where)
	}
	files = ix.under(mod, hasMod, p)
	if !hasMod && len(files) > 1 {
		seen := map[string]bool{}
		for _, f := range files {
			if seen[f.path] {
				return nil, false, "", nil, false, fmt.Errorf("file '%s' exists in multiple modules; specify 'module@/path'", f.path)
			}
			seen[f.path] = true
		}
	}
	exact := false
	for _, f := range files {
		if f.path == p {
			exact = true
			break
		}
	}
	if !hasMod && len(files) > 0 {
		same := true
		for _, f := range files[1:] {
			if !modulesEqual(f.mod, files[0].mod) {
				same = false
				break
			}
		}
		if same {
			mod, hasMod = files[0].mod, true
		}
	}
	return mod, hasMod, p, files, len(files) > 0 && !exact, nil
}

func (w *World) OperateFiles(nodeName, command string) (string, error) {
	n, err := w.requireLocal(nodeName)
	if err != nil {
		return "", err
	}
	words, err := shellWords(command)
	if err != nil {
		return "", err
	}
	if len(words) == 0 {
		return "", fmt.Errorf("empty command")
	}
	ix, err := w.indexFiles(n)
	if err != nil {
		return "", err
	}
	var lines []string
	switch words[0] {
	case "rm":
		lines, err = w.removeFiles(n, ix, words[1:])
	case "mv":
		lines, err = w.moveFiles(n, ix, words[1:])
	default:
		err = fmt.Errorf("unsupported command '%s'", words[0])
	}
	return joinLines(lines), err
}

func (w *World) removeFiles(n *Node, ix fileIndex, words []string) ([]string, error) {
	flags, args, err := fileArgs(words, "rRf")
	if err != nil {
		return nil, err
	}
	recursive := strings.ContainsAny(flags, "rR")
	var gone fileMoves
	var lines []string
	kept := n.Mappings
	for _, arg := range args {
		if rest, unmapped, ok := unmap(kept, arg); ok {
			kept = rest
			lines = append(lines, "unmapped "+unmapped)
			continue
		}
		_, _, p, files, dir, err := ix.source(arg)
		switch {
		case err != nil:
			return nil, err
		case len(files) == 0 && strings.Contains(flags, "f"):
			continue
		case len(files) == 0:
			return nil, fmt.Errorf("no such file '%s'", p)
		case dir && !recursive:
			return nil, fmt.Errorf("'%s' is a directory", p)
		}
		for _, f := range files {
			gone = append(gone, fileMove{mod: f.mod, hasMod: true, from: f.path})
			lines = append(lines, "removed "+f.path)
		}
	}
	if len(gone) > 0 {
		err = w.rewriteOwn(n, func(b Block, _ int) bool {
			if !b.IsFile {
				return true
			}
			return !gone.matchesBlock(b.Ref.Module, string(b.Path))
		})
	}
	if err == nil && len(kept) != len(n.Mappings) {
		saved := n.Mappings
		n.Mappings = kept
		if err = w.save(); err != nil {
			n.Mappings = saved
			err = fmt.Errorf("could not write '%s'", w.Composer)
		}
	}
	return lines, err
}

func (ix fileIndex) moveTarget(args []string) (tMod ModulePath, tHasMod bool, target string, into bool, err error) {
	if len(args) < 2 {
		return nil, false, "", false, fmt.Errorf("mv needs a source and a target")
	}
	last := args[len(args)-1]
	var trailingSlash bool
	if tMod, tHasMod, target, trailingSlash, err = parseFileOpArg(last); err != nil {
		return nil, false, "", false, err
	}
	into = ix.isDir(tMod, tHasMod, target) || trailingSlash
	if len(args) > 2 && !into {
		return nil, false, "", false, fmt.Errorf("target '%s' is not a directory", target)
	}
	return tMod, tHasMod, target, into, nil
}

func (ix fileIndex) planMoves(sources []string, tMod ModulePath, tHasMod bool, target string, into bool) (fileMoves, error) {
	var moves fileMoves
	for _, arg := range sources {
		sMod, sHasMod, p, files, dir, err := ix.source(arg)
		if err != nil {
			return nil, err
		}
		if len(files) == 0 {
			return nil, fmt.Errorf("no such file '%s'", p)
		}
		if tHasMod {
			for _, f := range files {
				if !modulesEqual(f.mod, tMod) {
					return nil, fmt.Errorf("cannot move '%s' across modules", p)
				}
			}
		}
		to := target
		if into {
			to = path.Join(target, path.Base(p))
		}
		if dir && strings.HasPrefix(to+"/", p+"/") {
			return nil, fmt.Errorf("cannot move '%s' into itself", p)
		}
		if sHasMod {
			exported := false
			for _, f := range files {
				if f.exported {
					exported = true
					break
				}
			}
			moves = append(moves, fileMove{
				mod:       sMod,
				hasMod:    true,
				from:      p,
				to:        to,
				dir:       dir,
				exported:  exported,
				ambiguous: ix.hasOtherModAt(sMod, p, dir),
				modExp:    ix.modExp,
			})
			continue
		}
		seenMods := map[string]bool{}
		for _, f := range files {
			mk := moduleKey(f.mod)
			if seenMods[mk] {
				continue
			}
			seenMods[mk] = true
			exported := false
			for _, f2 := range files {
				if modulesEqual(f2.mod, f.mod) && f2.exported {
					exported = true
					break
				}
			}
			moves = append(moves, fileMove{
				mod:       f.mod,
				hasMod:    true,
				from:      p,
				to:        to,
				dir:       dir,
				exported:  exported,
				ambiguous: ix.hasOtherModAt(f.mod, p, dir),
				modExp:    ix.modExp,
			})
		}
	}
	return moves, nil
}

func (ix fileIndex) settle(moves fileMoves) ([]string, error) {
	type moveItem struct {
		f  ownFile
		to string
	}
	moving := map[string]moveItem{}
	var order []string
	for _, m := range moves {
		for _, f := range ix.under(m.mod, m.hasMod, m.from) {
			k := mappingKey(f.mod, f.path)
			if _, ok := moving[k]; !ok {
				to, _ := m.apply(f.path)
				moving[k] = moveItem{f: f, to: to}
				order = append(order, k)
			}
		}
	}
	var lines []string
	taken := map[string]bool{}
	for _, k := range order {
		it := moving[k]
		to := it.to
		toKey := mappingKey(it.f.mod, to)
		_, leaves := moving[toKey]
		_, foreign := ix.foreign(it.f.mod, true, to)
		if taken[toKey] || foreign || ix.ownHas(it.f.mod, to) && !leaves || ix.isDir(it.f.mod, true, to) {
			return nil, fmt.Errorf("file '%s' already exists", to)
		}
		taken[toKey] = true
		lines = append(lines, it.f.path+" -> "+to)
	}
	return lines, nil
}

func (w *World) moveFiles(n *Node, ix fileIndex, words []string) ([]string, error) {
	_, args, err := fileArgs(words, "f")
	if err != nil {
		return nil, err
	}
	tMod, tHasMod, target, into, err := ix.moveTarget(args)
	if err != nil {
		return nil, err
	}
	moves, err := ix.planMoves(args[:len(args)-1], tMod, tHasMod, target, into)
	if err != nil {
		return nil, err
	}
	lines, err := ix.settle(moves)
	if err != nil {
		return nil, err
	}
	return lines, w.rewriteNodes(w.subtree(n), moves.edit)
}

func (r renaming) carried(bl Block) bool {
	for _, it := range bl.Items {
		if _, ok := r.applyItem(it); ok {
			return true
		}
	}
	return false
}

func (r renaming) movesDefinedItemAcrossModules(bl Block) bool {
	for _, def := range bl.Defines {
		if to, ok := r.applyItem(def); ok && !modulesEqual(def.Module, to.Module) {
			return true
		}
	}
	return false
}

func (w *World) checkItems(n *Node, r renaming) error {
	name := formatModule(ModulePath(r.from))
	rev, err := w.ancestry(formatNodePath(nodePath(*n)))
	if err != nil {
		return err
	}
	for _, base := range rev[1:] {
		for _, bl := range base.Own {
			if r.carried(bl) {
				return fmt.Errorf("%s '%s' is used in node '%s'", r.what(), name, base.Name)
			}
		}
	}
	found := false
	for _, sub := range w.subtree(n) {
		for _, bl := range sub.Own {
			if r.movesDefinedItemAcrossModules(bl) {
				return fmt.Errorf("cannot move defined %s '%s' to another module", r.what(), name)
			}
			if sub == n && r.carried(bl) {
				found = true
			}
		}
	}
	if !found {
		return fmt.Errorf("unknown %s '%s'", r.what(), name)
	}
	return nil
}

func (w *World) MapFile(nodeName, pathSpec, origin string, exported bool) error {
	n, err := w.requireLocal(nodeName)
	if err != nil {
		return err
	}
	mod, relPath, trailingSlash, err := ParseMappingPath(pathSpec)
	if err != nil {
		return err
	}
	if origin == "" {
		return fmt.Errorf("missing origin")
	}
	for _, existing := range n.Mappings {
		if existing.RelPath == relPath && modulesEqual(existing.Module, mod) {
			return fmt.Errorf("mapping '%s' already exists", relPath)
		}
	}
	cleanSpec := formatMappingPath(mod, relPath, trailingSlash)
	m := Mapping{
		PathSpec:      cleanSpec,
		Module:        mod,
		RelPath:       relPath,
		TrailingSlash: trailingSlash,
		Exported:      exported,
		Origin:        origin,
		OriginSpec:    origin,
	}
	if !filepath.IsAbs(origin) {
		m.Origin = filepath.Join(filepath.Dir(w.Composer), origin)
	}
	n.Mappings = append(n.Mappings, m)
	if err := w.save(); err != nil {
		n.Mappings = n.Mappings[:len(n.Mappings)-1]
		return fmt.Errorf("could not write '%s'", w.Composer)
	}
	return nil
}

func (w *World) OverrideBlock(nodeName, ref, text string) error {
	n, err := w.requireLocal(nodeName)
	if err != nil {
		return err
	}
	i, err := ownBlock(n, ref)
	if err != nil {
		return err
	}
	arch, err := ParseArchive([]byte(text), n.Archive)
	if err != nil {
		return err
	}
	if len(arch.Blocks) == 0 {
		return fmt.Errorf("empty block text")
	}
	for _, bl := range arch.Blocks {
		if bl.Ref.key() != n.Own[i].Ref.key() || bl.IsFile != n.Own[i].IsFile {
			return fmt.Errorf("block '%s' is not applied to '%s'", bl.Ref, n.Own[i].Ref)
		}
	}
	blank := n.Own[i].Comment
	blank = blank[:len(blank)-len(strings.TrimLeft(blank, " \t\r\n"))]
	arch.Blocks[0].Comment = blank + strings.TrimLeft(arch.Blocks[0].Comment, " \t\r\n")
	var b strings.Builder
	joinBlocks(&b, n.Own[:i])
	joinBlocks(&b, arch.Blocks)
	joinBlocks(&b, n.Own[i+1:])
	b.WriteString(n.Trailing)
	data, next, err := w.compacted(n, b.String())
	if err != nil {
		return err
	}
	return store(n, data, next)
}

func (w *World) DeleteBlock(nodeName, ref string) error {
	n, err := w.requireLocal(nodeName)
	if err != nil {
		return err
	}
	i, err := ownBlock(n, ref)
	if err != nil {
		return err
	}
	return w.rewriteOwn(n, func(_ Block, at int) bool { return at != i })
}

func (w *World) MoveBlock(nodeName, ref, toName string) error {
	n, err := w.requireLocal(nodeName)
	if err != nil {
		return err
	}
	to, err := w.requireLocal(toName)
	if err != nil {
		return err
	}
	if n == to {
		return fmt.Errorf("block '%s' is already in node '%s'", ref, to.Name)
	}
	i, err := ownBlock(n, ref)
	if err != nil {
		return err
	}
	var from, into strings.Builder
	joinBlocks(&from, n.Own[:i])
	joinBlocks(&from, n.Own[i+1:])
	from.WriteString(n.Trailing)
	joinBlocks(&into, to.Own)
	joinBlocks(&into, n.Own[i:i+1])
	into.WriteString(to.Trailing)
	fromData, fromArch, err := w.compacted(n, from.String())
	if err != nil {
		return err
	}
	intoData, intoArch, err := w.compacted(to, into.String())
	if err != nil {
		return err
	}
	if err := store(to, intoData, intoArch); err != nil {
		return err
	}
	return store(n, fromData, fromArch)
}

func (r renaming) refs(bl Block) []ChunkRef {
	var out []ChunkRef
	add := func(ref ChunkRef) {
		if to, ok := r.applyRef(ref); ok {
			out = append(out, to)
		}
	}
	for _, part := range bl.Parts {
		if part.Ref == nil {
			continue
		}
		if part.Ref.Chunk != "" {
			add(part.Ref.ChunkRef)
		}
		for _, f := range part.Ref.Filters {
			add(f.Ref)
		}
	}
	for _, f := range bl.Filters {
		add(f.Ref)
	}
	return out
}

func (w *World) compacted(n *Node, text string) ([]byte, *Archive, error) {
	arch, err := ParseArchive([]byte(text), n.Archive)
	if err != nil {
		return nil, nil, err
	}
	base, err := w.baseBlocks(n)
	if err != nil {
		return nil, nil, err
	}
	next := *n
	next.Own, next.Trailing = arch.Blocks, arch.Trailing
	return compactOwn(base, &next)
}

func rawUsesRelativeChunkMod(raw string) (ModulePath, bool) {
	p := &parser{src: []byte(raw), expr: true}
	var rawMod ModulePath
	var leadingRoot, explicitMod bool
	var err error
	for {
		var kind byte
		var n int
		rawMod, leadingRoot, explicitMod, _, kind, n, err = p.parseModSeg(qOpt{allowEOF: true, dotOK: true})
		if err != nil {
			return nil, false
		}
		if kind == ':' && n == 2 {
			p.i += 2
			continue
		}
		break
	}
	if !explicitMod || leadingRoot || !hasRel(rawMod) {
		return nil, false
	}
	return rawMod, true
}

func rawLabelsIndependentOfBlockMod(raw string) bool {
	p := &parser{src: []byte(raw), expr: true}
	first := true
	for {
		rawMod, leadingRoot, explicitMod, _, kind, n, err := p.parseModSeg(qOpt{allowEOF: true, dotOK: true})
		if err != nil || kind != ':' || n != 2 {
			return true
		}
		if first && !explicitMod {
			return false
		}
		if explicitMod && !leadingRoot && len(rawMod) > 0 && isRelName(rawMod[0]) {
			return false
		}
		first = false
		p.i += 2
	}
}

func formatMappingPath(mod ModulePath, relPath string, trailingSlash bool) string {
	p := relPath
	if trailingSlash {
		p += "/"
	}
	if len(mod) == 0 {
		return p
	}
	return encodeModule(mod) + "@/" + encodeName(Name(p))
}

func parseFileOpArg(arg string) (mod ModulePath, hasMod bool, p string, trailingSlash bool, err error) {
	if strings.Contains(arg, "@/") {
		pr := &parser{src: []byte(arg), expr: true}
		rawMod, _, explicitMod, name, _, n, perr := pr.parseModSeg(qOpt{allowEOF: true, fileName: true})
		if perr != nil || n != 0 || pr.i != len(pr.src) {
			return nil, false, "", false, fmt.Errorf("invalid path '%s'", arg)
		}
		s := string(name)
		trailingSlash = strings.HasSuffix(s, "/")
		rel, cerr := cleanPath(s)
		if cerr != nil {
			return nil, false, "", false, fmt.Errorf("invalid path '%s'", arg)
		}
		return rawMod, explicitMod, rel, trailingSlash, nil
	}
	trailingSlash = strings.HasSuffix(arg, "/")
	rel, cerr := cleanPath(arg)
	if cerr != nil {
		return nil, false, "", false, cerr
	}
	return nil, false, rel, trailingSlash, nil
}

func scanSpans(raw string) ([]nameSpan, error) {
	s := &spanScanner{p: parser{src: []byte(raw)}}
	if err := s.header(); err != nil {
		return nil, err
	}
	if err := s.body(); err != nil {
		return nil, err
	}
	return s.spans, nil
}

func encodeName(n Name) string {
	return strings.ReplaceAll(string(n), "@", "@@")
}

func encodeModule(m ModulePath) string {
	parts := make([]string, len(m))
	for i, n := range m {
		parts[i] = encodeName(n)
	}
	return strings.Join(parts, "@/")
}

func encodeFileHeader(mod ModulePath, filePath Name) string {
	if len(mod) == 0 {
		return encodeName(filePath)
	}
	return encodeModule(mod) + "@/" + encodeName(filePath)
}

func encodeRefInContext(r ChunkRef, inBody bool, blockMod ModulePath) string {
	var b strings.Builder
	for i, label := range r.Labels {
		if i == 0 {
			var defaultMod ModulePath
			if inBody {
				defaultMod = blockMod
			}
			if !modulesEqual(label.Module, defaultMod) {
				if len(label.Module) == 0 {
					b.WriteString("@/")
				} else {
					b.WriteString(encodeModule(label.Module) + "@/")
				}
			}
		} else if !modulesEqual(label.Module, r.Labels[i-1].Module) {
			if len(label.Module) == 0 {
				b.WriteString("@/")
			} else {
				b.WriteString(encodeModule(label.Module) + "@/")
			}
		}
		b.WriteString(encodeName(label.Name) + "@:")
	}
	if len(r.Module) > 0 {
		b.WriteString(encodeModule(r.Module) + "@/")
	}
	b.WriteString(encodeName(r.Chunk))
	return b.String()
}

func refPath(ref ChunkRef) []Name {
	return append(append([]Name{}, ref.Module...), ref.Chunk)
}

func rewriteRaw(bl Block, edit func(Block, nameSpan) (string, bool)) (string, error) {
	spans, err := scanSpans(bl.Raw)
	if err != nil {
		return "", err
	}
	raw := bl.Raw
	for i := len(spans) - 1; i >= 0; i-- {
		sp := spans[i]
		if text, ok := edit(bl, sp); ok {
			old := raw[sp.start:sp.end]
			inner := strings.TrimLeft(old, " \t\r\n")
			lead := old[:len(old)-len(inner)]
			trail := inner[len(strings.TrimRight(inner, " \t\r\n")):]
			raw = raw[:sp.start] + lead + text + trail + raw[sp.end:]
		}
	}
	return raw, nil
}

func shellWords(cmd string) ([]string, error) {
	var words []string
	var word strings.Builder
	open := false
	quote := byte(0)
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		switch {
		case quote != 0 && c == quote:
			quote = 0
		case quote == '\'', quote == '"' && c != '\\':
			word.WriteByte(c)
		case c == '\\':
			if i+1 == len(cmd) {
				return nil, fmt.Errorf("unterminated escape in command")
			}
			i++
			word.WriteByte(cmd[i])
			open = true
		case c == '\'' || c == '"':
			quote = c
			open = true
		case isWS(c):
			if open {
				words = append(words, word.String())
				word.Reset()
				open = false
			}
		default:
			word.WriteByte(c)
			open = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated quote in command")
	}
	if open {
		words = append(words, word.String())
	}
	return words, nil
}

func fileArgs(words []string, allowed string) (flags string, args []string, err error) {
	i := 0
	for ; i < len(words); i++ {
		w := words[i]
		if w == "--" {
			i++
			break
		}
		if len(w) < 2 || w[0] != '-' {
			break
		}
		for _, c := range w[1:] {
			if !strings.ContainsRune(allowed, c) {
				return "", nil, fmt.Errorf("unsupported option '%s'", w)
			}
		}
		flags += w[1:]
	}
	return flags, words[i:], nil
}

func cleanPath(arg string) (string, error) {
	p := path.Clean(arg)
	if arg == "" || p == "." || p == ".." || strings.HasPrefix(p, "../") || path.IsAbs(p) {
		return "", fmt.Errorf("invalid path '%s'", arg)
	}
	return p, nil
}

func unmap(maps []Mapping, arg string) ([]Mapping, string, bool) {
	if mod, relPath, _, err := ParseMappingPath(arg); err == nil {
		for i, m := range maps {
			if m.RelPath == relPath && modulesEqual(m.Module, mod) {
				return append(append([]Mapping{}, maps[:i]...), maps[i+1:]...), m.RelPath, true
			}
		}
	}
	p := path.Clean(arg)
	for i, m := range maps {
		if m.RelPath == p {
			return append(append([]Mapping{}, maps[:i]...), maps[i+1:]...), m.RelPath, true
		}
	}
	return maps, "", false
}

func ownBlock(n *Node, ref string) (int, error) {
	for i, bl := range n.Own {
		if blockRef(bl) == ref {
			return i, nil
		}
	}
	return 0, fmt.Errorf("unknown block '%s'", ref)
}

func joinBlocks(b *strings.Builder, blocks []Block) {
	for i, bl := range blocks {
		b.WriteString(bl.Comment)
		b.WriteString(bl.Raw)
		if endsWithBareAt(bl.Raw) {
			b.WriteByte('\n')
		} else if strings.HasSuffix(bl.Raw, "@.") {
			nextText := ""
			if i+1 < len(blocks) {
				nextText = blocks[i+1].Comment
				if nextText == "" {
					nextText = blocks[i+1].Raw
				}
			}
			if nextText == "" || !startsWithLineBreak(nextText) {
				b.WriteByte('\n')
			}
		}
	}
}

func store(n *Node, data []byte, arch *Archive) error {
	if err := writeFileKeepMode(n.Archive, data); err != nil {
		return fmt.Errorf("could not write '%s'", n.Archive)
	}
	n.Own, n.Trailing = arch.Blocks, arch.Trailing
	return nil
}

func encodeItem(it Item) string {
	if len(it.Module) == 0 {
		return encodeName(it.Name)
	}
	return encodeModule(it.Module) + "@/" + encodeName(it.Name)
}
