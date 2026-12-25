package litar

import (
	"cmp"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
)

type resolvedChunk struct {
	chain []Label
	base  BaseChunk
}

type chainEntry struct {
	label       Label
	base        BaseChunk
	chain       []Label
	conflict    bool
	conflictMsg string
}

type scopeFile struct {
	module     ModulePath
	path       string
	executable bool
	archive    bool
	mapping    bool
	dir        bool
	origin     string
	readOnly   bool
	blockIdx   int
}

type upwardEdge struct {
	pos int
	p   BaseChunk
	pk  string
}

type scopeState struct {
	mod            ModulePath
	blockIdxs      []int
	mappingIdxs    []int
	baseChunks     map[string]BaseChunk
	fileChunks     map[string]BaseChunk
	posByBase      map[string][]int
	baseHasPropRef map[string]bool
	upwardByChild  map[string][]upwardEdge
	specHeaders    []ChunkRef
	posHdrChain    [][]Label
	posHdrOK       []bool
	chains         map[string]*chainEntry
	definedItems   map[string]Item
	files          []scopeFile
	filesByPath    map[string]scopeFile
	fileConflict   error
}

type resolvedBlock struct {
	headerChain []Label
	partRefs    map[int]resolvedChunk
	partFilters map[int][]resolvedChunk
	blkFilters  []resolvedChunk
}

type nodeAnalysis struct {
	chain      []Block
	mappings   []Mapping
	meta       map[string]moduleMeta
	overridden []bool
	scopes     map[string]*scopeState
	blocks     []resolvedBlock
	err        error
}

type ownCandidate struct {
	label  Label
	target ChunkRef
}

func (s *scopeState) addScopeFile(sf scopeFile) {
	if existing, dup := s.filesByPath[sf.path]; dup {
		if s.fileConflict == nil {
			if existing.archive && sf.mapping || existing.mapping && sf.archive {
				s.fileConflict = fmt.Errorf("file '%s' is defined as both an archive file and a mapping", sf.path)
			} else {
				s.fileConflict = fmt.Errorf("conflicting files at path '%s' in scope of module '%s'", sf.path, formatModule(s.mod))
			}
		}
		return
	}
	s.filesByPath[sf.path] = sf
	s.files = append(s.files, sf)
}

func (s *scopeState) checkDirectoryPrefixes() {
	if s.fileConflict != nil || len(s.files) < 2 {
		return
	}
	paths := make([]string, len(s.files))
	for i, f := range s.files {
		paths[i] = f.path
	}
	slices.Sort(paths)
	for i := 0; i+1 < len(paths); i++ {
		if strings.HasPrefix(paths[i+1], paths[i]+"/") {
			s.fileConflict = fmt.Errorf("invalid file path '%s': conflicts with '%s'", paths[i+1], paths[i])
			return
		}
	}
}

func (s *scopeState) assign(l Label, b BaseChunk, chain []Label) bool {
	k := lbKey(l, b)
	if hasDuplicateLabel(chain) {
		msg := fmt.Sprintf("cyclic specialization chain '%s' on chunk '%s'", formatCanonicalChunk(chain, b), b)
		if ent := s.chains[k]; ent != nil {
			if !ent.conflict {
				ent.conflict = true
				ent.conflictMsg = msg
			}
		} else {
			s.chains[k] = &chainEntry{label: l, base: b, conflict: true, conflictMsg: msg}
		}
		return false
	}
	ent := s.chains[k]
	if ent == nil {
		s.chains[k] = &chainEntry{label: l, base: b, chain: copyChain(chain)}
		return true
	}
	if ent.conflict || chainsEqual(ent.chain, chain) {
		return false
	}
	ent.conflict = true
	ent.conflictMsg = fmt.Sprintf(
		"conflicting specialization chains for label '%s' on chunk '%s': '%s' vs '%s'",
		l, b, formatCanonicalChunk(ent.chain, b), formatCanonicalChunk(chain, b),
	)
	return false
}

func (s *scopeState) resolveRef(ref ChunkRef) ([]Label, BaseChunk, bool) {
	b := ref.base()
	if _, ok := s.baseChunks[b.key()]; !ok {
		return nil, BaseChunk{}, false
	}
	if len(ref.Labels) == 0 {
		return nil, b, true
	}
	if len(ref.Labels) == 1 {
		ent := s.chains[lbKey(ref.Labels[0], b)]
		if ent == nil || ent.conflict {
			return nil, BaseChunk{}, false
		}
		return ent.chain, b, true
	}
	k := ref.Labels[0]
	rest := ChunkRef{Labels: ref.Labels[1:], Module: ref.Module, Chunk: ref.Chunk}
	rChain, _, ok := s.resolveRef(rest)
	if !ok {
		return nil, BaseChunk{}, false
	}
	ent := s.chains[lbKey(k, b)]
	if ent == nil || ent.conflict {
		return nil, BaseChunk{}, false
	}
	want := append([]Label{k}, rChain...)
	if !chainsEqual(ent.chain, want) {
		return nil, BaseChunk{}, false
	}
	return ent.chain, b, true
}

func (s *scopeState) resolveHeader(ref ChunkRef) ([]Label, BaseChunk, bool) {
	if len(ref.Labels) == 0 {
		b := ref.base()
		if _, ok := s.baseChunks[b.key()]; !ok {
			return nil, BaseChunk{}, false
		}
		return nil, b, true
	}
	l := ref.Labels[0]
	target := ChunkRef{Labels: ref.Labels[1:], Module: ref.Module, Chunk: ref.Chunk}
	tChain, b, ok := s.resolveRef(target)
	if !ok {
		return nil, BaseChunk{}, false
	}
	ent := s.chains[lbKey(l, b)]
	if ent == nil || ent.conflict {
		return nil, BaseChunk{}, false
	}
	want := append([]Label{l}, tChain...)
	if !chainsEqual(ent.chain, want) {
		return nil, BaseChunk{}, false
	}
	return ent.chain, b, true
}

func (s *scopeState) sortedEntries() []*chainEntry {
	keys := make([]string, 0, len(s.chains))
	for k, ent := range s.chains {
		if !ent.conflict {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	out := make([]*chainEntry, len(keys))
	for i, k := range keys {
		out[i] = s.chains[k]
	}
	return out
}

func (s *scopeState) closeStep2(chain []Block) {
	for {
		for {
			for s.step2a(chain) {
			}
			if !s.step2b(chain) {
				break
			}
		}
		if !s.step2c(chain) {
			break
		}
	}
}

func (s *scopeState) step2a(_ []Block) bool {
	changed := false
	for _, ref := range s.specHeaders {
		l := ref.Labels[0]
		target := ChunkRef{Labels: ref.Labels[1:], Module: ref.Module, Chunk: ref.Chunk}
		if tChain, b, ok := s.resolveRef(target); ok {
			if s.assign(l, b, append([]Label{l}, tChain...)) {
				changed = true
			}
		}
	}
	return changed
}

func (s *scopeState) step2b(chain []Block) bool {
	entries := s.sortedEntries()
	slices.SortStableFunc(entries, func(a, b *chainEntry) int {
		return cmp.Compare(len(a.chain), len(b.chain))
	})
	changed := false
	changedLen := 0
	for _, ent := range entries {
		if changed && len(ent.chain) > changedLen {
			break
		}
		edges := s.upwardByChild[ent.base.key()]
		for _, edge := range edges {
			if s.followedByMatchingSet(chain, edge.pos, edge.pk, ent.label, ent.chain) {
				continue
			}
			if s.assign(ent.label, edge.p, ent.chain) {
				changed = true
				changedLen = len(ent.chain)
			}
		}
	}
	return changed
}

func (s *scopeState) resolvePosHeader(chain []Block, pos int) ([]Label, bool) {
	if s.posHdrOK[pos] {
		return s.posHdrChain[pos], true
	}
	h, _, ok := s.resolveHeader(chain[s.blockIdxs[pos]].Ref)
	if ok {
		s.posHdrChain[pos] = h
		s.posHdrOK[pos] = true
	}
	return h, ok
}

func (s *scopeState) followedByMatchingSet(chain []Block, pos int, pk string, l Label, cChain []Label) bool {
	for _, pos2 := range s.posByBase[pk] {
		if pos2 <= pos {
			continue
		}
		b2 := chain[s.blockIdxs[pos2]]
		if b2.Op != OpSet {
			continue
		}
		if len(b2.Ref.Labels) > 0 && labelsEqual(b2.Ref.Labels[0], l) {
			return true
		}
		if h2, ok := s.resolvePosHeader(chain, pos2); ok && isChainSuffix(h2, cChain) {
			return true
		}
	}
	return false
}

func (s *scopeState) step2c(chain []Block) bool {
	type effBlk struct {
		idx int
		h   []Label
	}
	changed := false
	entries := s.sortedEntries()
	for _, ent := range entries {
		pk := ent.base.key()
		if !s.baseHasPropRef[pk] {
			continue
		}
		pChain := ent.chain
		var eff []effBlk
		for _, pos := range s.posByBase[pk] {
			idx := s.blockIdxs[pos]
			b := chain[idx]
			h, ok := s.resolvePosHeader(chain, pos)
			if !ok || !isChainSuffix(h, pChain) {
				continue
			}
			if b.Op == OpSet {
				eff = eff[:0]
			}
			eff = append(eff, effBlk{idx: idx, h: h})
		}
		for _, eb := range eff {
			if len(eb.h) >= len(pChain) {
				continue
			}
			r := pChain[:len(pChain)-len(eb.h)]
			b := chain[eb.idx]
			for k := len(r) - 1; k >= 0; k-- {
				rPrime := r[k:]
				for _, pt := range b.Parts {
					if pt.Ref == nil || pt.Ref.NoPropagate || pt.Ref.Chunk == "" {
						continue
					}
					inner := pt.Ref.ChunkRef
					if len(inner.Labels) == 0 {
						c := inner.base()
						if _, ok := s.baseChunks[c.key()]; ok {
							if s.assign(rPrime[0], c, rPrime) {
								changed = true
							}
						}
					} else if sChain, c, ok := s.resolveRef(inner); ok {
						combined := append(copyChain(rPrime), sChain...)
						if s.assign(rPrime[0], c, combined) {
							changed = true
						}
					}
				}
			}
		}
	}
	return changed
}

func (s *scopeState) instantiateOwnModuleRefs(chain []Block) {
	var specCands []ownCandidate
	var unspecCands []ownCandidate

	addCand := func(n ModulePath, ref ChunkRef) {
		if ref.Chunk == "" || len(ref.Labels) == 0 {
			return
		}
		l := ref.Labels[0]
		if !modulesEqual(l.Module, n) {
			return
		}
		target := ChunkRef{Labels: ref.Labels[1:], Module: ref.Module, Chunk: ref.Chunk}
		if len(target.Labels) > 0 {
			specCands = append(specCands, ownCandidate{label: l, target: target})
		} else {
			b := target.base()
			if _, ok := s.baseChunks[b.key()]; ok {
				unspecCands = append(unspecCands, ownCandidate{label: l, target: target})
			}
		}
	}

	for _, idx := range s.blockIdxs {
		b := chain[idx]
		n := b.Module()
		if !isModuleAncestorOrSelf(n, s.mod) {
			continue
		}
		for _, pt := range b.Parts {
			if pt.Ref == nil {
				continue
			}
			if !pt.Ref.Declare {
				addCand(n, pt.Ref.ChunkRef)
			}
			for _, f := range pt.Ref.Filters {
				addCand(n, f.Ref)
			}
		}
		for _, f := range b.Filters {
			addCand(n, f.Ref)
		}
	}

	runSpecPass := func() bool {
		anyAdded := false
		for {
			type inst struct {
				l     Label
				b     BaseChunk
				chain []Label
			}
			var batch []inst
			for _, cand := range specCands {
				tChain, b, ok := s.resolveRef(cand.target)
				if !ok {
					continue
				}
				if _, exists := s.chains[lbKey(cand.label, b)]; !exists {
					batch = append(batch, inst{l: cand.label, b: b, chain: append([]Label{cand.label}, tChain...)})
				}
			}
			if len(batch) == 0 {
				break
			}
			added := false
			for _, it := range batch {
				if s.assign(it.l, it.b, it.chain) {
					added = true
				}
			}
			s.closeStep2(chain)
			if !added {
				break
			}
			anyAdded = true
		}
		return anyAdded
	}

	runSpecPass()
	pendingBases := map[string]BaseChunk{}
	for _, cand := range unspecCands {
		b := cand.target.base()
		if _, exists := s.chains[lbKey(cand.label, b)]; !exists {
			pendingBases[b.key()] = b
		}
	}
	if len(pendingBases) == 0 {
		return
	}
	if len(pendingBases) == 1 {
		prior := map[string]bool{}
		for k := range s.chains {
			prior[k] = true
		}
		added := false
		for _, cand := range unspecCands {
			b := cand.target.base()
			if !prior[lbKey(cand.label, b)] {
				if s.assign(cand.label, b, []Label{cand.label}) {
					added = true
				}
			}
		}
		s.closeStep2(chain)
		if added {
			runSpecPass()
		}
		return
	}

	processed := map[string]bool{}
	for {
		var remBases []BaseChunk
		for bk, b := range pendingBases {
			if !processed[bk] {
				remBases = append(remBases, b)
			}
		}
		if len(remBases) == 0 {
			break
		}
		tiers := s.unspecPropagationTiers(chain, remBases)
		progressed := false
		for _, tier := range tiers {
			inTier := map[string]bool{}
			hasCand := false
			for _, b := range tier {
				bk := b.key()
				if processed[bk] {
					continue
				}
				inTier[bk] = true
				if _, ok := pendingBases[bk]; ok {
					hasCand = true
				}
			}
			for bk := range inTier {
				processed[bk] = true
			}
			if !hasCand {
				continue
			}
			progressed = true
			prior := map[string]bool{}
			for k := range s.chains {
				prior[k] = true
			}
			added := false
			for _, cand := range unspecCands {
				b := cand.target.base()
				if inTier[b.key()] && !prior[lbKey(cand.label, b)] {
					if s.assign(cand.label, b, []Label{cand.label}) {
						added = true
					}
				}
			}
			s.closeStep2(chain)
			if added {
				runSpecPass()
				// New chains from this tier may unlock specialized references in remaining chunks; recompute tiers.
				break
			}
		}
		if !progressed {
			break
		}
		rem := false
		for bk := range pendingBases {
			if !processed[bk] {
				rem = true
				break
			}
		}
		if !rem {
			break
		}
	}
}

func (s *scopeState) unspecPropagationTiers(chain []Block, targetBases []BaseChunk) [][]BaseChunk {
	bases := append([]BaseChunk(nil), targetBases...)
	slices.SortFunc(bases, compareBaseChunks)
	n := len(bases)
	idxOf := make(map[string]int, n)
	for i, b := range bases {
		idxOf[b.key()] = i
	}
	adj := make([][]int, n)
	for i, p := range bases {
		reached := s.freshReach(chain, p)
		for ck := range reached {
			if j, ok := idxOf[ck]; ok && j != i {
				adj[i] = append(adj[i], j)
			}
		}
		slices.Sort(adj[i])
	}
	return condenseTiers(bases, adj)
}

func (s *scopeState) freshReach(chain []Block, start BaseChunk) map[string]bool {
	fresh := Label{Module: ModulePath{"\x00fresh"}, Name: "\x00fresh"}
	fChains := map[string][]Label{start.key(): {fresh}}
	fConflict := map[string]bool{}
	reached := map[string]bool{start.key(): true}

	assignFresh := func(b BaseChunk, ch []Label) bool {
		bk := b.key()
		reached[bk] = true
		if fConflict[bk] {
			return false
		}
		if hasDuplicateLabel(ch) {
			fConflict[bk] = true
			return false
		}
		cur, ok := fChains[bk]
		if !ok {
			fChains[bk] = copyChain(ch)
			return true
		}
		if !chainsEqual(cur, ch) {
			fConflict[bk] = true
		}
		return false
	}

	type effBlk struct {
		idx int
		h   []Label
	}
	for {
		// 2b upward for fresh
		for {
			upChanged := false
			keys := make([]string, 0, len(fChains))
			for ck := range fChains {
				if !fConflict[ck] {
					keys = append(keys, ck)
				}
			}
			slices.Sort(keys)
			for _, ck := range keys {
				cChain := fChains[ck]
				for _, edge := range s.upwardByChild[ck] {
					if s.followedByMatchingSet(chain, edge.pos, edge.pk, fresh, cChain) {
						continue
					}
					if assignFresh(edge.p, cChain) {
						upChanged = true
					}
				}
			}
			if !upChanged {
				break
			}
		}

		// 2c downward for fresh
		downChanged := false
		keys := make([]string, 0, len(fChains))
		for k := range fChains {
			if !fConflict[k] {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		for _, pk := range keys {
			if !s.baseHasPropRef[pk] {
				continue
			}
			pChain := fChains[pk]
			var eff []effBlk
			for _, pos := range s.posByBase[pk] {
				idx := s.blockIdxs[pos]
				b := chain[idx]
				h, ok := s.resolvePosHeader(chain, pos)
				if !ok || !isChainSuffix(h, pChain) {
					continue
				}
				if b.Op == OpSet {
					eff = eff[:0]
				}
				eff = append(eff, effBlk{idx: idx, h: h})
			}
			for _, eb := range eff {
				if len(eb.h) >= len(pChain) {
					continue
				}
				r := pChain[:len(pChain)-len(eb.h)]
				// Only r[0:] starts with fresh; shorter suffixes have non-fresh leftmost labels already closed in s.
				rPrime := r
				b := chain[eb.idx]
				for _, pt := range b.Parts {
					if pt.Ref == nil || pt.Ref.NoPropagate || pt.Ref.Chunk == "" {
						continue
					}
					inner := pt.Ref.ChunkRef
					if len(inner.Labels) == 0 {
						c := inner.base()
						if _, ok := s.baseChunks[c.key()]; ok {
							if assignFresh(c, rPrime) {
								downChanged = true
							}
						}
					} else if sChain, c, ok := s.resolveRef(inner); ok {
						if assignFresh(c, append(copyChain(rPrime), sChain...)) {
							downChanged = true
						}
					}
				}
			}
		}
		if !downChanged {
			break
		}
	}
	return reached
}

func (na *nodeAnalysis) validate(allFileChunks map[string]BaseChunk) error {
	// 1. Check scope conflicts, cross-scope chain consistency, and file conflicts in deterministic module order.
	scopeKeys := make([]string, 0, len(na.scopes))
	for k := range na.scopes {
		scopeKeys = append(scopeKeys, k)
	}
	slices.Sort(scopeKeys)

	globalChains := map[string]*chainEntry{}
	for _, sk := range scopeKeys {
		s := na.scopes[sk]
		if s.fileConflict != nil {
			return s.fileConflict
		}
		ckeys := make([]string, 0, len(s.chains))
		for ck := range s.chains {
			ckeys = append(ckeys, ck)
		}
		slices.Sort(ckeys)
		for _, ck := range ckeys {
			ent := s.chains[ck]
			if ent.conflict {
				return fmt.Errorf("%s", ent.conflictMsg)
			}
			if prev, exists := globalChains[ck]; exists && !chainsEqual(prev.chain, ent.chain) {
				return fmt.Errorf(
					"conflicting specialization chains across scopes for label '%s' on chunk '%s': '%s' vs '%s'",
					ent.label, ent.base, formatCanonicalChunk(prev.chain, ent.base), formatCanonicalChunk(ent.chain, ent.base),
				)
			}
			globalChains[ck] = ent
		}
	}

	// 2. Lexically check every non-overridden block against Scope(b.Module()).
	for i, b := range na.chain {
		if na.overridden[i] || b.Ref.Chunk == ".meta" {
			continue
		}
		m := b.Module()
		s := na.scopes[moduleKey(m)]
		var rb resolvedBlock
		if !b.IsFile {
			if _, isFile := allFileChunks[b.Ref.base().key()]; isFile {
				return fmt.Errorf("file '%s' cannot be specialized or extended", b.Ref.base())
			}
			hChain, _, ok := s.resolveHeader(b.Ref)
			if !ok {
				return fmt.Errorf("chunk '%s' is not defined", b.Ref.String())
			}
			rb.headerChain = hChain
		}

		for pi, pt := range b.Parts {
			if pt.Ref == nil {
				continue
			}
			if pt.Ref.Chunk != "" {
				if _, isFile := allFileChunks[pt.Ref.base().key()]; isFile {
					return fmt.Errorf("file '%s' cannot be contained by other chunks", pt.Ref.base())
				}
				var (
					rChain []Label
					rBase  BaseChunk
					ok     bool
				)
				if pt.Ref.Declare {
					if len(pt.Ref.Labels) == 0 {
						if !modulesEqual(pt.Ref.Module, m) {
							return fmt.Errorf("declared chunk '%s' must belong to module '%s'", pt.Ref.ChunkRef, formatModule(m))
						}
					} else if !modulesEqual(pt.Ref.Labels[0].Module, m) {
						return fmt.Errorf("declared chunk '%s' must have leftmost label in module '%s'", pt.Ref.ChunkRef, formatModule(m))
					}
					rChain, rBase, ok = s.resolveHeader(pt.Ref.ChunkRef)
				} else {
					rChain, rBase, ok = s.resolveRef(pt.Ref.ChunkRef)
				}
				if !ok {
					return fmt.Errorf("chunk '%s' is not defined", pt.Ref.ChunkRef.String())
				}
				if rb.partRefs == nil {
					rb.partRefs = map[int]resolvedChunk{}
				}
				rb.partRefs[pi] = resolvedChunk{chain: rChain, base: rBase}
			}
			if len(pt.Ref.Filters) > 0 {
				flist := make([]resolvedChunk, len(pt.Ref.Filters))
				for fi, f := range pt.Ref.Filters {
					if _, isFile := allFileChunks[f.Ref.base().key()]; isFile {
						return fmt.Errorf("file '%s' cannot be used as a filter", f.Ref.base())
					}
					fChain, fBase, ok := s.resolveRef(f.Ref)
					if !ok {
						return fmt.Errorf("chunk '%s' is not defined", f.Ref.String())
					}
					flist[fi] = resolvedChunk{chain: fChain, base: fBase}
				}
				if rb.partFilters == nil {
					rb.partFilters = map[int][]resolvedChunk{}
				}
				rb.partFilters[pi] = flist
			}
		}

		if len(b.Filters) > 0 {
			rb.blkFilters = make([]resolvedChunk, len(b.Filters))
			for fi, f := range b.Filters {
				if _, isFile := allFileChunks[f.Ref.base().key()]; isFile {
					return fmt.Errorf("file '%s' cannot be used as a filter", f.Ref.base())
				}
				fChain, fBase, ok := s.resolveRef(f.Ref)
				if !ok {
					return fmt.Errorf("chunk '%s' is not defined", f.Ref.String())
				}
				rb.blkFilters[fi] = resolvedChunk{chain: fChain, base: fBase}
			}
		}

		for _, it := range b.Items {
			if _, ok := s.definedItems[it.key()]; !ok {
				return fmt.Errorf("item '%s' is not defined", formatItem(it))
			}
		}

		na.blocks[i] = rb
	}
	return nil
}

func (na *nodeAnalysis) scopeFor(mod ModulePath) *scopeState {
	if s := na.scopes[moduleKey(mod)]; s != nil {
		return s
	}
	// If queried for an unknown module path, build an inherited scope view on demand.
	modExp := make(map[string]bool, len(na.meta))
	for k, m := range na.meta {
		modExp[k] = m.Exported
	}
	allFiles := map[string]BaseChunk{}
	for _, b := range na.chain {
		if b.IsFile {
			fb := b.Ref.base()
			allFiles[fb.key()] = fb
		}
	}
	s := buildScope(mod, na.chain, na.mappings, na.overridden, modExp, allFiles)
	na.scopes[moduleKey(mod)] = s
	return s
}

func (na *nodeAnalysis) resolveTopLevel(ref ChunkRef) (resolvedChunk, *scopeState, error) {
	var targetMod ModulePath
	if len(ref.Labels) > 0 {
		targetMod = ref.Labels[0].Module
	} else {
		targetMod = ref.Module
	}
	s := na.scopeFor(targetMod)
	if ref.Chunk == "" {
		return resolvedChunk{}, s, nil
	}
	if len(ref.Labels) == 0 {
		fb := ref.base()
		if _, isFile := s.fileChunks[fb.key()]; isFile {
			return resolvedChunk{base: fb}, s, nil
		}
	}
	if chain, base, ok := s.resolveRef(ref); ok {
		return resolvedChunk{chain: chain, base: base}, s, nil
	}
	// Allow ad-hoc top-level specialization (e.g. -p 'ad_hoc@:template') when the label has no
	// conflicting chain yet and its target resolves in Scope(targetMod).
	if len(ref.Labels) > 0 {
		l := ref.Labels[0]
		target := ChunkRef{Labels: ref.Labels[1:], Module: ref.Module, Chunk: ref.Chunk}
		if tChain, base, ok := s.resolveRef(target); ok {
			if ent := s.chains[lbKey(l, base)]; ent == nil {
				combined := append([]Label{l}, tChain...)
				if !hasDuplicateLabel(combined) {
					return resolvedChunk{chain: combined, base: base}, s, nil
				}
			}
		}
	}
	return resolvedChunk{}, s, fmt.Errorf("chunk '%s' is not defined", ref.String())
}

func (na *nodeAnalysis) resolveQueryChain(ref ChunkRef) (resolvedChunk, error) {
	var targetMod ModulePath
	if len(ref.Labels) > 0 {
		targetMod = ref.Labels[0].Module
	} else {
		targetMod = ref.Module
	}
	s := na.scopeFor(targetMod)
	base := ref.base()
	if len(ref.Labels) > 0 {
		if ent := s.chains[lbKey(ref.Labels[0], base)]; ent != nil && ent.conflict {
			return resolvedChunk{}, fmt.Errorf("%s", ent.conflictMsg)
		}
	}
	if chain, b, ok := s.resolveRef(ref); ok {
		return resolvedChunk{chain: chain, base: b}, nil
	}
	if len(ref.Labels) > 0 {
		l := ref.Labels[0]
		target := ChunkRef{Labels: ref.Labels[1:], Module: ref.Module, Chunk: ref.Chunk}
		if tChain, b, ok := s.resolveRef(target); ok {
			if ent := s.chains[lbKey(l, b)]; ent == nil {
				return resolvedChunk{chain: append([]Label{l}, tChain...), base: b}, nil
			}
		}
	}
	return resolvedChunk{chain: copyChain(ref.Labels), base: base}, nil
}

func (na *nodeAnalysis) blockHeaderChain(idx int) []Label {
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
	return b.Ref.Labels
}

func moduleKey(m ModulePath) string {
	var b strings.Builder
	writeNames(&b, m)
	return b.String()
}

func lbKey(l Label, b BaseChunk) string {
	return l.key() + "\x00" + b.key()
}

func hasDuplicateLabel(chain []Label) bool {
	for i := 0; i < len(chain); i++ {
		for j := i + 1; j < len(chain); j++ {
			if labelsEqual(chain[i], chain[j]) {
				return true
			}
		}
	}
	return false
}

func inScope(itemMod ModulePath, exported bool, targetMod ModulePath, modExported map[string]bool) bool {
	lcp := 0
	for lcp < len(targetMod) && lcp < len(itemMod) && targetMod[lcp] == itemMod[lcp] {
		lcp++
	}
	if len(itemMod) <= len(targetMod) && lcp == len(itemMod) {
		return true
	}
	if !exported {
		return false
	}
	for d := lcp + 2; d <= len(itemMod); d++ {
		if !modExported[moduleKey(itemMod[:d])] {
			return false
		}
	}
	return true
}

func extractModuleMeta(chain []Block) (map[string]moduleMeta, map[string]bool, []bool, error) {
	meta := map[string]moduleMeta{}
	modExp := map[string]bool{}
	lastMetaIdx := map[string]int{}
	for i, b := range chain {
		if b.IsFile || b.Ref.Chunk != ".meta" {
			continue
		}
		if len(b.Ref.Labels) > 0 {
			return nil, nil, nil, fmt.Errorf("'.meta' cannot be specialized")
		}
		if b.Op != OpSet {
			return nil, nil, nil, fmt.Errorf("'.meta' is paired only with @=")
		}
		var sb strings.Builder
		for _, pt := range b.Parts {
			if pt.Ref != nil {
				return nil, nil, nil, fmt.Errorf("'.meta' cannot contain chunk references")
			}
			sb.WriteString(pt.Text)
		}
		m, err := parseMetaJSON(sb.String())
		if err != nil {
			return nil, nil, nil, fmt.Errorf("meta chunk '%s': %w", b.Ref.String(), err)
		}
		k := moduleKey(b.Ref.Module)
		meta[k] = m
		modExp[k] = m.Exported
		lastMetaIdx[k] = i
	}
	overridden := make([]bool, len(chain))
	for i, b := range chain {
		if !b.IsFile && b.Ref.Chunk == ".meta" {
			if lastMetaIdx[moduleKey(b.Ref.Module)] != i {
				overridden[i] = true
			}
		}
	}
	return meta, modExp, overridden, nil
}

func effectiveMappings(mappings []Mapping) []Mapping {
	if len(mappings) == 0 {
		return nil
	}
	idxByKey := map[string]int{}
	var out []Mapping
	for _, m := range mappings {
		k := mappingKey(m.Module, m.RelPath)
		if idx, ok := idxByKey[k]; ok {
			out[idx] = m
		} else {
			idxByKey[k] = len(out)
			out = append(out, m)
		}
	}
	return out
}

func collectAllModules(chain []Block, mappings []Mapping) []ModulePath {
	seen := map[string]ModulePath{"": nil}
	addMod := func(m ModulePath) {
		for k := 0; k <= len(m); k++ {
			sub := copyModule(m[:k])
			key := moduleKey(sub)
			if _, ok := seen[key]; !ok {
				seen[key] = sub
			}
		}
	}
	addRef := func(r ChunkRef) {
		addMod(r.Module)
		for _, l := range r.Labels {
			addMod(l.Module)
		}
	}
	for _, b := range chain {
		addMod(b.Module())
		addRef(b.Ref)
		for _, pt := range b.Parts {
			if pt.Ref != nil {
				addRef(pt.Ref.ChunkRef)
				for _, f := range pt.Ref.Filters {
					addRef(f.Ref)
				}
			}
		}
		for _, f := range b.Filters {
			addRef(f.Ref)
		}
		for _, it := range b.Items {
			addMod(it.Module)
		}
	}
	for _, m := range mappings {
		addMod(m.Module)
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]ModulePath, len(keys))
	for i, k := range keys {
		out[i] = seen[k]
	}
	return out
}

func initialOverridden(chain []Block, metaOverridden []bool) []bool {
	overridden := append([]bool(nil), metaOverridden...)
	lastFile := map[string]int{}
	for i, b := range chain {
		if b.IsFile {
			k := b.Ref.base().key()
			if prev, ok := lastFile[k]; ok {
				overridden[prev] = true
			}
			lastFile[k] = i
			continue
		}
		if b.Ref.Chunk == ".meta" || b.Op != OpSet {
			continue
		}
		base := b.Ref.base()
		for prev := 0; prev < i; prev++ {
			if overridden[prev] || chain[prev].IsFile || chain[prev].Ref.Chunk == ".meta" {
				continue
			}
			if !baseChunksEqual(chain[prev].Ref.base(), base) {
				continue
			}
			if isChainSuffix(b.Ref.Labels, chain[prev].Ref.Labels) {
				overridden[prev] = true
			}
		}
	}
	return overridden
}

func computeOverridden(
	chain []Block,
	mappings []Mapping,
	metaOverridden []bool,
	modExp map[string]bool,
	fileByBase map[string]BaseChunk,
	allMods []ModulePath,
	hasOwnCandBlock []bool,
) ([]bool, map[string]*scopeState) {
	if allMods == nil {
		allMods = collectAllModules(chain, mappings)
	}
	overridden := initialOverridden(chain, metaOverridden)
	type prefixResult struct {
		ov []bool
		sc map[string]*scopeState
	}
	prefixes := map[int]prefixResult{}
	prefixAt := func(end int) ([]bool, map[string]*scopeState) {
		if cached, ok := prefixes[end]; ok {
			return cached.ov, cached.sc
		}
		ov, sc := computeOverridden(chain[:end], mappings, metaOverridden[:end], modExp, fileByBase, nil, hasOwnCandBlock[:end])
		prefixes[end] = prefixResult{ov: ov, sc: sc}
		return ov, sc
	}

	var scopes map[string]*scopeState
	for {
		scopes = make(map[string]*scopeState, len(allMods))
		scopeCache := make(map[string]*scopeState, len(allMods))
		for _, m := range allMods {
			fp := scopeFingerprint(m, chain, mappings, overridden, modExp, hasOwnCandBlock)
			if cached, ok := scopeCache[fp]; ok && cached.fileConflict == nil {
				scopes[moduleKey(m)] = cached
				continue
			}
			built := buildScope(m, chain, mappings, overridden, modExp, fileByBase)
			if built.fileConflict == nil {
				scopeCache[fp] = built
			}
			scopes[moduleKey(m)] = built
		}
		refined := false
		for i, b := range chain {
			if overridden[i] || b.IsFile || b.Ref.Chunk == ".meta" {
				continue
			}
			baseI := b.Ref.base()
			hasLaterSet := false
			for j := i + 1; j < len(chain); j++ {
				bj := chain[j]
				if !overridden[j] && !bj.IsFile && bj.Ref.Chunk != ".meta" && bj.Op == OpSet && baseChunksEqual(bj.Ref.base(), baseI) {
					hasLaterSet = true
					break
				}
			}
			if !hasLaterSet {
				continue
			}
			si := scopes[moduleKey(b.Module())]
			hiBase, _, okIBase := si.resolveHeader(b.Ref)
			for j := i + 1; j < len(chain); j++ {
				bj := chain[j]
				if overridden[j] || bj.IsFile || bj.Ref.Chunk == ".meta" || bj.Op != OpSet {
					continue
				}
				if !baseChunksEqual(bj.Ref.base(), baseI) {
					continue
				}
				hi, okI := hiBase, okIBase
				if !okI {
					ovJ, scJ := prefixAt(j)
					if ovJ[i] {
						overridden[i] = true
						refined = true
						break
					}
					hi, _, okI = scJ[moduleKey(b.Module())].resolveHeader(b.Ref)
					if !okI && i+1 < j {
						_, scI := prefixAt(i + 1)
						hi, _, okI = scI[moduleKey(b.Module())].resolveHeader(b.Ref)
					}
				}
				if !okI {
					continue
				}
				sj := scopes[moduleKey(bj.Module())]
				hj, _, okJ := sj.resolveHeader(bj.Ref)
				if !okJ && j+1 < len(chain) {
					_, scJ1 := prefixAt(j + 1)
					hj, _, okJ = scJ1[moduleKey(bj.Module())].resolveHeader(bj.Ref)
				}
				if okJ && isChainSuffix(hj, hi) {
					overridden[i] = true
					refined = true
					break
				}
			}
		}
		if !refined {
			break
		}
	}
	return overridden, scopes
}

func analyzeNode(chain []Block, rawMappings []Mapping) *nodeAnalysis {
	mappings := effectiveMappings(rawMappings)
	meta, modExp, metaOverridden, err := extractModuleMeta(chain)
	if err != nil {
		return &nodeAnalysis{chain: chain, mappings: mappings, err: err}
	}

	fileByBase := map[string]BaseChunk{}
	for _, b := range chain {
		if b.IsFile {
			base := b.Ref.base()
			fileByBase[base.key()] = base
		}
	}
	for _, m := range mappings {
		base := BaseChunk{Module: m.Module, Chunk: Name(m.RelPath)}
		fileByBase[base.key()] = base
	}

	allMods := collectAllModules(chain, mappings)

	hasOwnCandBlock := make([]bool, len(chain))
	for i, b := range chain {
		if b.Ref.Chunk == ".meta" {
			continue
		}
		n := b.Module()
		check := func(r ChunkRef) bool {
			return r.Chunk != "" && len(r.Labels) > 0 && modulesEqual(r.Labels[0].Module, n)
		}
		found := false
		for _, pt := range b.Parts {
			if pt.Ref == nil {
				continue
			}
			if !pt.Ref.Declare && check(pt.Ref.ChunkRef) {
				found = true
				break
			}
			for _, f := range pt.Ref.Filters {
				if check(f.Ref) {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			for _, f := range b.Filters {
				if check(f.Ref) {
					found = true
					break
				}
			}
		}
		hasOwnCandBlock[i] = found
	}

	overridden, scopes := computeOverridden(chain, mappings, metaOverridden, modExp, fileByBase, allMods, hasOwnCandBlock)

	// Check ordinary chunk vs file/mapping same-name collisions in any module.
	ordByBase := map[string]BaseChunk{}
	for i, b := range chain {
		if b.Ref.Chunk == ".meta" {
			continue
		}
		if !b.IsFile && len(b.Ref.Labels) == 0 {
			base := b.Ref.base()
			ordByBase[base.key()] = base
		}
		if !overridden[i] {
			for _, pt := range b.Parts {
				if pt.Ref != nil && pt.Ref.Declare && len(pt.Ref.Labels) == 0 && pt.Ref.Chunk != "" {
					base := pt.Ref.base()
					ordByBase[base.key()] = base
				}
			}
		}
	}
	for k, fb := range fileByBase {
		if _, collision := ordByBase[k]; collision {
			return &nodeAnalysis{
				chain:    chain,
				mappings: mappings,
				meta:     meta,
				err:      fmt.Errorf("'%s' is defined as both a file and an ordinary chunk", fb),
			}
		}
	}

	na := &nodeAnalysis{
		chain:      chain,
		mappings:   mappings,
		meta:       meta,
		overridden: overridden,
		scopes:     scopes,
		blocks:     make([]resolvedBlock, len(chain)),
	}
	na.err = na.validate(fileByBase)
	return na
}

func scopeFingerprint(mod ModulePath, chain []Block, mappings []Mapping, overridden []bool, modExp map[string]bool, hasOwnCandBlock []bool) string {
	var b strings.Builder
	var num [20]byte
	for i, bl := range chain {
		if overridden[i] || bl.Ref.Chunk == ".meta" {
			continue
		}
		if inScope(bl.Module(), bl.Exported, mod, modExp) {
			b.Write(strconv.AppendInt(num[:0], int64(i), 10))
			if hasOwnCandBlock[i] && isModuleAncestorOrSelf(bl.Module(), mod) {
				b.WriteByte('*')
			}
			b.WriteByte(',')
		}
	}
	b.WriteByte('|')
	for i, m := range mappings {
		if inScope(m.Module, m.Exported, mod, modExp) {
			b.Write(strconv.AppendInt(num[:0], int64(i), 10))
			b.WriteByte(',')
		}
	}
	return b.String()
}

func buildScope(mod ModulePath, chain []Block, mappings []Mapping, overridden []bool, modExp map[string]bool, allFileChunks map[string]BaseChunk) *scopeState {
	s := &scopeState{
		mod:            mod,
		baseChunks:     map[string]BaseChunk{},
		fileChunks:     map[string]BaseChunk{},
		posByBase:      map[string][]int{},
		baseHasPropRef: map[string]bool{},
		upwardByChild:  map[string][]upwardEdge{},
		chains:         map[string]*chainEntry{},
		definedItems:   map[string]Item{},
		filesByPath:    map[string]scopeFile{},
	}
	for i, b := range chain {
		if overridden[i] || b.Ref.Chunk == ".meta" {
			continue
		}
		if inScope(b.Module(), b.Exported, mod, modExp) {
			s.blockIdxs = append(s.blockIdxs, i)
		}
	}
	for i, m := range mappings {
		if inScope(m.Module, m.Exported, mod, modExp) {
			s.mappingIdxs = append(s.mappingIdxs, i)
		}
	}
	s.posHdrChain = make([][]Label, len(s.blockIdxs))
	s.posHdrOK = make([]bool, len(s.blockIdxs))

	// Step 1: Collect base chunks (and visible file chunks, defined items, and files).
	for pos, idx := range s.blockIdxs {
		b := chain[idx]
		for _, def := range b.Defines {
			s.definedItems[def.key()] = def
		}
		if b.IsFile {
			fb := b.Ref.base()
			s.fileChunks[fb.key()] = fb
			s.addScopeFile(scopeFile{
				module:     b.Ref.Module,
				path:       string(b.Path),
				executable: b.Executable,
				archive:    true,
				blockIdx:   idx,
			})
			for _, pt := range b.Parts {
				if pt.Ref != nil && pt.Ref.Declare && pt.Ref.Chunk != "" {
					if len(pt.Ref.Labels) == 0 {
						db := pt.Ref.base()
						if _, isFile := allFileChunks[db.key()]; !isFile {
							s.baseChunks[db.key()] = db
						}
					} else {
						s.specHeaders = append(s.specHeaders, pt.Ref.ChunkRef)
					}
				}
			}
			continue
		}
		base := b.Ref.base()
		bk := base.key()
		s.posByBase[bk] = append(s.posByBase[bk], pos)
		if len(b.Ref.Labels) == 0 {
			if _, isFile := allFileChunks[bk]; !isFile {
				s.baseChunks[bk] = base
			}
		} else {
			s.specHeaders = append(s.specHeaders, b.Ref)
		}
		for _, pt := range b.Parts {
			if pt.Ref != nil && !pt.Ref.NoPropagate && pt.Ref.Chunk != "" {
				s.baseHasPropRef[bk] = true
			}
			if pt.Ref != nil && pt.Ref.Declare && pt.Ref.Chunk != "" {
				if len(pt.Ref.Labels) == 0 {
					db := pt.Ref.base()
					if _, isFile := allFileChunks[db.key()]; !isFile {
						s.baseChunks[db.key()] = db
					}
				} else {
					s.specHeaders = append(s.specHeaders, pt.Ref.ChunkRef)
				}
			}
		}
	}
	for pos, idx := range s.blockIdxs {
		b := chain[idx]
		if b.IsFile || b.Ref.Chunk == ".meta" || len(b.Ref.Labels) > 0 {
			continue
		}
		p := b.Ref.base()
		pk := p.key()
		if _, ok := s.baseChunks[pk]; !ok {
			continue
		}
		for _, pt := range b.Parts {
			if pt.Ref == nil || pt.Ref.NoPropagate || pt.Ref.Chunk == "" || len(pt.Ref.Labels) > 0 {
				continue
			}
			ck := pt.Ref.base().key()
			if _, ok := s.baseChunks[ck]; ok {
				s.upwardByChild[ck] = append(s.upwardByChild[ck], upwardEdge{pos: pos, p: p, pk: pk})
			}
		}
	}
	for _, idx := range s.mappingIdxs {
		m := mappings[idx]
		isDir := m.TrailingSlash
		if !isDir && m.Origin != "" {
			if st, err := os.Stat(m.Origin); err == nil && st.IsDir() {
				isDir = true
			}
		}
		s.addScopeFile(scopeFile{
			module:   m.Module,
			path:     m.RelPath,
			mapping:  true,
			dir:      isDir,
			origin:   m.Origin,
			readOnly: m.ReadOnly,
		})
	}
	s.checkDirectoryPrefixes()

	// Step 2: Close explicit specializations.
	s.closeStep2(chain)

	// Step 3: Instantiate own-module references.
	s.instantiateOwnModuleRefs(chain)

	return s
}

func compareBaseChunks(a, b BaseChunk) int {
	for i := 0; i < len(a.Module) && i < len(b.Module); i++ {
		if c := cmp.Compare(a.Module[i], b.Module[i]); c != 0 {
			return c
		}
	}
	if c := cmp.Compare(len(a.Module), len(b.Module)); c != 0 {
		return c
	}
	return cmp.Compare(a.Chunk, b.Chunk)
}

func condenseTiers(bases []BaseChunk, adj [][]int) [][]BaseChunk {
	n := len(bases)
	index := 0
	indices := make([]int, n)
	lowlink := make([]int, n)
	onStack := make([]bool, n)
	for i := range indices {
		indices[i] = -1
	}
	var stack []int
	var sccs [][]int
	sccOf := make([]int, n)

	var strongConnect func(v int)
	strongConnect = func(v int) {
		indices[v] = index
		lowlink[v] = index
		index++
		stack = append(stack, v)
		onStack[v] = true
		for _, w := range adj[v] {
			if indices[w] == -1 {
				strongConnect(w)
				if lowlink[w] < lowlink[v] {
					lowlink[v] = lowlink[w]
				}
			} else if onStack[w] && indices[w] < lowlink[v] {
				lowlink[v] = indices[w]
			}
		}
		if lowlink[v] == indices[v] {
			id := len(sccs)
			var comp []int
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				onStack[w] = false
				sccOf[w] = id
				comp = append(comp, w)
				if w == v {
					break
				}
			}
			slices.Sort(comp)
			sccs = append(sccs, comp)
		}
	}
	for i := 0; i < n; i++ {
		if indices[i] == -1 {
			strongConnect(i)
		}
	}

	numSCC := len(sccs)
	dagAdj := make([][]int, numSCC)
	inDeg := make([]int, numSCC)
	seenEdge := map[[2]int]bool{}
	for u := 0; u < n; u++ {
		su := sccOf[u]
		for _, v := range adj[u] {
			sv := sccOf[v]
			if su != sv && !seenEdge[[2]int{su, sv}] {
				seenEdge[[2]int{su, sv}] = true
				dagAdj[su] = append(dagAdj[su], sv)
				inDeg[sv]++
			}
		}
	}

	// Deterministic Kahn topological order using min element index of each SCC as tie-breaker.
	var ready []int
	for id := 0; id < numSCC; id++ {
		if inDeg[id] == 0 {
			ready = append(ready, id)
		}
	}
	sortReady := func() {
		slices.SortFunc(ready, func(a, b int) int {
			return cmp.Compare(sccs[a][0], sccs[b][0])
		})
	}
	sortReady()

	out := make([][]BaseChunk, 0, numSCC)
	for len(ready) > 0 {
		u := ready[0]
		ready = ready[1:]
		tier := make([]BaseChunk, len(sccs[u]))
		for i, idx := range sccs[u] {
			tier[i] = bases[idx]
		}
		out = append(out, tier)
		added := false
		for _, v := range dagAdj[u] {
			inDeg[v]--
			if inDeg[v] == 0 {
				ready = append(ready, v)
				added = true
			}
		}
		if added {
			sortReady()
		}
	}
	return out
}
