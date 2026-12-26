package litar

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
)

type resolvedChunk struct {
	chain []Label
	base  BaseChunk
}

type matchedBlock struct {
	idx    int
	header []Label
}

type nodeFileIndex struct {
	order     []string
	byPath    map[string]scopeFile
	conflicts map[string]error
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
	modExp     map[string]bool
	fileBases  map[string]BaseChunk
	overridden []bool
	scopes     map[string]*scopeState
	blocks     []resolvedBlock
	err        error
}

type ownCandidate struct {
	label  Label
	target ChunkRef
}

func (rc resolvedChunk) key() string {
	return canonicalChunkKey(rc.chain, rc.base)
}

func (rc resolvedChunk) String() string {
	return formatCanonicalChunk(rc.chain, rc.base)
}

func (rc resolvedChunk) module() ModulePath {
	if len(rc.chain) > 0 {
		return rc.chain[0].Module
	}
	return rc.base.Module
}

func (rc resolvedChunk) isBase() bool {
	return len(rc.chain) == 0
}

func (rc resolvedChunk) baseKey() string {
	return rc.base.key()
}

func (rc resolvedChunk) matchesHeader(header []Label) bool {
	return isChainSuffix(header, rc.chain)
}

func (rc resolvedChunk) remainder(header []Label) []Label {
	return rc.chain[:len(rc.chain)-len(header)]
}

func (rc resolvedChunk) propagate(prefix []Label) (resolvedChunk, error) {
	if len(prefix) == 0 {
		return rc, nil
	}
	target := append(copyChain(prefix), rc.chain...)
	if hasDuplicateLabel(target) {
		return resolvedChunk{}, fmt.Errorf("cyclic specialization chain '%s' on chunk '%s'", formatCanonicalChunk(target, rc.base), rc.base)
	}
	return resolvedChunk{chain: target, base: rc.base}, nil
}

func (ix nodeFileIndex) entries() []scopeFile {
	out := make([]scopeFile, 0, len(ix.order))
	for _, p := range ix.order {
		out = append(out, ix.byPath[p])
	}
	return out
}

func (ix nodeFileIndex) lookup(path string) (scopeFile, error) {
	if err := ix.conflicts[path]; err != nil {
		return scopeFile{}, err
	}
	sf, ok := ix.byPath[path]
	if !ok {
		return scopeFile{}, fmt.Errorf("file '%s' is not defined", path)
	}
	return sf, nil
}

func (sf scopeFile) isDir() bool {
	return sf.dir && !sf.archive
}

func (sf scopeFile) isMapping() bool {
	return sf.mapping && !sf.archive
}

func (sf scopeFile) filePath() string {
	return sf.path
}

func (sf scopeFile) fileModule() ModulePath {
	return sf.module
}

func (sf scopeFile) fileOrigin() string {
	return sf.origin
}

func (rb resolvedBlock) header() []Label {
	return rb.headerChain
}

func (rb resolvedBlock) partRef(pi int) resolvedChunk {
	return rb.partRefs[pi]
}

func (rb resolvedBlock) partFiltersAt(pi int) []resolvedChunk {
	return rb.partFilters[pi]
}

func (rb resolvedBlock) blockFilter(fi int) resolvedChunk {
	return rb.blkFilters[fi]
}

func (s *scopeState) recordDeclaredRefs(b Block, allFileChunks map[string]BaseChunk) {
	for _, pt := range b.Parts {
		if pt.Ref == nil || !pt.Ref.Declare || pt.Ref.Chunk == "" {
			continue
		}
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
	rChain, _, ok := s.resolveRef(ref.tail())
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
	tChain, b, ok := s.resolveRef(ref.tail())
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
		if tChain, b, ok := s.resolveRef(ref.tail()); ok {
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

func (s *scopeState) effectiveMatches(chain []Block, pk string, pChain []Label) []matchedBlock {
	var eff []matchedBlock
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
		eff = append(eff, matchedBlock{idx: idx, header: h})
	}
	return eff
}

func (s *scopeState) propagateBlockRefs(b Block, prefix []Label, emit func(c BaseChunk, ch []Label) bool) bool {
	changed := false
	for _, pt := range b.Parts {
		if pt.Ref == nil || pt.Ref.NoPropagate || pt.Ref.Chunk == "" {
			continue
		}
		inner := pt.Ref.ChunkRef
		if len(inner.Labels) == 0 {
			c := inner.base()
			if _, ok := s.baseChunks[c.key()]; ok && emit(c, prefix) {
				changed = true
			}
		} else if sChain, c, ok := s.resolveRef(inner); ok {
			if emit(c, append(copyChain(prefix), sChain...)) {
				changed = true
			}
		}
	}
	return changed
}

func (s *scopeState) step2c(chain []Block) bool {
	changed := false
	for _, ent := range s.sortedEntries() {
		pk := ent.base.key()
		if !s.baseHasPropRef[pk] {
			continue
		}
		pChain := ent.chain
		for _, eb := range s.effectiveMatches(chain, pk, pChain) {
			if len(eb.header) >= len(pChain) {
				continue
			}
			r := pChain[:len(pChain)-len(eb.header)]
			b := chain[eb.idx]
			for k := len(r) - 1; k >= 0; k-- {
				rPrime := r[k:]
				if s.propagateBlockRefs(b, rPrime, func(c BaseChunk, ch []Label) bool {
					return s.assign(rPrime[0], c, ch)
				}) {
					changed = true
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
		target := ref.tail()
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
		b.forEachUse(func(ref ChunkRef, declare, _, _ bool) {
			if !declare {
				addCand(n, ref)
			}
		})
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
			for _, eb := range s.effectiveMatches(chain, pk, pChain) {
				if len(eb.header) >= len(pChain) {
					continue
				}
				// Only r[0:] starts with fresh; shorter suffixes have non-fresh leftmost labels already closed in s.
				r := pChain[:len(pChain)-len(eb.header)]
				if s.propagateBlockRefs(chain[eb.idx], r, assignFresh) {
					downChanged = true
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
		if na.overridden[i] || b.isMeta() {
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

func (s *scopeState) resolveAdHoc(ref ChunkRef) ([]Label, BaseChunk, bool) {
	if len(ref.Labels) == 0 {
		return nil, BaseChunk{}, false
	}
	l := ref.Labels[0]
	tChain, base, ok := s.resolveRef(ref.tail())
	if !ok {
		return nil, BaseChunk{}, false
	}
	if s.chains[lbKey(l, base)] != nil {
		return nil, BaseChunk{}, false
	}
	combined := append([]Label{l}, tChain...)
	if hasDuplicateLabel(combined) {
		return nil, BaseChunk{}, false
	}
	return combined, base, true
}

func (s *scopeState) resolveUseOrRaw(u ChunkRef) []Label {
	if ch, _, ok := s.resolveRef(u); ok {
		return ch
	}
	return u.Labels
}

func (s *scopeState) canPropagateNeeded(base BaseChunk, header, rNeeded []Label) bool {
	neededOnB := append(copyChain(rNeeded), header...)
	if hasDuplicateLabel(neededOnB) {
		return false
	}
	if len(neededOnB) == 0 {
		return true
	}
	if ent := s.chains[lbKey(neededOnB[0], base)]; ent != nil && !ent.conflict {
		return isChainSuffix(header, ent.chain) && chainsEqual(ent.chain[:len(ent.chain)-len(header)], rNeeded)
	}
	return true
}

func (s *scopeState) applyView(ops []ViewOp) ([]viewFile, error) {
	if s.fileConflict != nil {
		return nil, s.fileConflict
	}
	selected := map[string]bool{}
	for _, op := range ops {
		arg := string(op.Name)
		if arg == "/" {
			if op.Kind == ViewAdd {
				for _, sf := range s.files {
					selected[sf.path] = true
				}
			} else {
				clear(selected)
			}
			continue
		}
		if err := validFilePath(arg); err != nil {
			return nil, err
		}
		matched := 0
		prefix := arg + "/"
		for _, sf := range s.files {
			if sf.path == arg || strings.HasPrefix(sf.path, prefix) {
				matched++
				if op.Kind == ViewAdd {
					selected[sf.path] = true
				} else {
					delete(selected, sf.path)
				}
			}
		}
		if matched == 0 {
			return nil, fmt.Errorf("file '%s' is not defined", arg)
		}
	}
	var out []viewFile
	for _, sf := range s.files {
		if !selected[sf.path] {
			continue
		}
		out = append(out, viewFile{
			module:     sf.module,
			path:       sf.path,
			executable: sf.executable && sf.archive,
			origin:     sf.origin,
			archive:    sf.archive,
			dir:        sf.dir && !sf.archive,
			readOnly:   sf.readOnly,
		})
	}
	return out, nil
}

func (na *nodeAnalysis) scopeFor(mod ModulePath) *scopeState {
	if na.scopes == nil {
		na.scopes = map[string]*scopeState{}
	}
	if s := na.scopes[moduleKey(mod)]; s != nil {
		return s
	}
	overridden := na.overridden
	if overridden == nil {
		overridden = make([]bool, len(na.chain))
	}
	s := buildScope(mod, na.chain, na.mappings, overridden, na.modExp, na.fileBases)
	na.scopes[moduleKey(mod)] = s
	return s
}

func (na *nodeAnalysis) check() error {
	return na.err
}

func (na *nodeAnalysis) isOverridden(idx int) bool {
	return idx >= 0 && idx < len(na.overridden) && na.overridden[idx]
}

func (na *nodeAnalysis) isFileBase(b BaseChunk) bool {
	_, ok := na.fileBases[b.key()]
	return ok
}

func (na *nodeAnalysis) isFileChunk(rc resolvedChunk) bool {
	return rc.isBase() && na.isFileBase(rc.base)
}

func (na *nodeAnalysis) block(idx int) Block {
	return na.chain[idx]
}

func (na *nodeAnalysis) resolved(idx int) resolvedBlock {
	return na.blocks[idx]
}

func (na *nodeAnalysis) viewFiles(mod ModulePath, ops []ViewOp) ([]viewFile, error) {
	return na.scopeFor(mod).applyView(ops)
}

func (na *nodeAnalysis) resolveInScope(scopeMod ModulePath, ref ChunkRef) (resolvedChunk, *scopeState, error) {
	s := na.scopeFor(scopeMod)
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
	if len(ref.Labels) > 0 && isModuleAncestorOrSelf(ref.Labels[0].Module, scopeMod) {
		if chain, base, ok := s.resolveAdHoc(ref); ok {
			return resolvedChunk{chain: chain, base: base}, s, nil
		}
	}
	return resolvedChunk{}, s, fmt.Errorf("chunk '%s' is not defined", ref.String())
}

func (na *nodeAnalysis) resolveFilter(evalMod ModulePath, f Filter) (resolvedChunk, error) {
	if na.isFileBase(f.Ref.base()) {
		return resolvedChunk{}, fmt.Errorf("file '%s' cannot be used as a filter", f.Ref.base())
	}
	rc, _, err := na.resolveInScope(evalMod, f.Ref)
	if err != nil {
		return resolvedChunk{}, fmt.Errorf("chunk '%s' is not defined", f.Ref.String())
	}
	return rc, nil
}

func (na *nodeAnalysis) hashMatchedBlocks(w io.Writer, indices []int, rc resolvedChunk) {
	for _, idx := range indices {
		b := na.chain[idx]
		rb := na.blocks[idx]
		if !isChainSuffix(rb.headerChain, rc.chain) {
			continue
		}
		fmt.Fprintf(w, "%d:%s\x00%s\x00", len(b.Raw), b.Raw, canonicalChunkKey(rb.headerChain, b.Ref.base()))
		for pi, pt := range b.Parts {
			if pt.Ref == nil {
				continue
			}
			if pt.Ref.Chunk != "" {
				fmt.Fprintf(w, "r%d:%s\x00", pi, rb.partRefs[pi].key())
			}
			for fi, fr := range rb.partFilters[pi] {
				fmt.Fprintf(w, "pf%d:%d:%s\x00", pi, fi, fr.key())
			}
		}
		for fi, fr := range rb.blkFilters {
			fmt.Fprintf(w, "bf%d:%s\x00", fi, fr.key())
		}
	}
}

func (na *nodeAnalysis) resolveTopLevel(ref ChunkRef) (resolvedChunk, *scopeState, error) {
	return na.resolveInScope(ref.module(), ref)
}

func (na *nodeAnalysis) resolveQueryChain(ref ChunkRef) (resolvedChunk, error) {
	s := na.scopeFor(ref.module())
	base := ref.base()
	if len(ref.Labels) > 0 {
		if ent := s.chains[lbKey(ref.Labels[0], base)]; ent != nil && ent.conflict {
			return resolvedChunk{}, fmt.Errorf("%s", ent.conflictMsg)
		}
	}
	if chain, b, ok := s.resolveRef(ref); ok {
		return resolvedChunk{chain: chain, base: b}, nil
	}
	if chain, b, ok := s.resolveAdHoc(ref); ok {
		return resolvedChunk{chain: chain, base: b}, nil
	}
	return resolvedChunk{chain: copyChain(ref.Labels), base: base}, nil
}

func (na *nodeAnalysis) headerChain(idx int) []Label {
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

func (na *nodeAnalysis) matchingBlockIndices(ref ChunkRef) ([]int, error) {
	rc, err := na.resolveQueryChain(ref)
	if err != nil {
		return nil, err
	}
	var out []int
	for i, b := range na.chain {
		if b.isMeta() || !baseChunksEqual(b.Ref.base(), rc.base) {
			continue
		}
		if b.IsFile && len(rc.chain) > 0 {
			continue
		}
		if isChainSuffix(na.headerChain(i), rc.chain) {
			out = append(out, i)
		}
	}
	return out, nil
}

func (na *nodeAnalysis) matchingBlocks(ref ChunkRef) ([]Block, error) {
	idxs, err := na.matchingBlockIndices(ref)
	if err != nil {
		return nil, err
	}
	out := make([]Block, len(idxs))
	for i, idx := range idxs {
		out[i] = na.chain[idx]
	}
	return out, nil
}

func (na *nodeAnalysis) matchingBlocksInScope(scopeMod ModulePath, ref ChunkRef) ([]Block, error) {
	rc, _, err := na.resolveInScope(scopeMod, ref)
	if err != nil {
		return nil, err
	}
	var out []Block
	for i, b := range na.chain {
		if b.isMeta() || !inScope(b.Module(), b.Exported, scopeMod, na.modExp) {
			continue
		}
		if !baseChunksEqual(b.Ref.base(), rc.base) {
			continue
		}
		if b.IsFile && len(rc.chain) > 0 {
			continue
		}
		if isChainSuffix(na.headerChain(i), rc.chain) {
			out = append(out, b)
		}
	}
	return out, nil
}

func (na *nodeAnalysis) effectiveBlockIndices(ref ChunkRef) ([]int, bool, error) {
	matched, err := na.matchingBlockIndices(ref)
	if err != nil {
		return nil, false, err
	}
	if len(matched) == 0 {
		return nil, false, nil
	}
	var eff []int
	for _, idx := range matched {
		if na.chain[idx].Op == OpSet {
			eff = []int{idx}
		} else {
			eff = append(eff, idx)
		}
	}
	return eff, true, nil
}

func (na *nodeAnalysis) effectiveBlocks(ref ChunkRef) ([]Block, bool, error) {
	idxs, ok, err := na.effectiveBlockIndices(ref)
	if err != nil || !ok {
		return nil, ok, err
	}
	out := make([]Block, len(idxs))
	for i, idx := range idxs {
		out[i] = na.chain[idx]
	}
	return out, true, nil
}

func (na *nodeAnalysis) effectiveBlocksInScope(scopeMod ModulePath, ref ChunkRef) ([]Block, bool, error) {
	rc, s, err := na.resolveInScope(scopeMod, ref)
	if err != nil {
		return nil, false, err
	}
	var eff []Block
	for _, idx := range s.blockIdxs {
		b := na.chain[idx]
		if !baseChunksEqual(b.Ref.base(), rc.base) {
			continue
		}
		if b.IsFile && len(rc.chain) > 0 {
			continue
		}
		if !isChainSuffix(na.headerChain(idx), rc.chain) {
			continue
		}
		if b.Op == OpSet {
			eff = []Block{b}
		} else {
			eff = append(eff, b)
		}
	}
	if len(eff) == 0 {
		return nil, false, nil
	}
	return eff, true, nil
}

func (na *nodeAnalysis) blockDepends(idx int, qRC resolvedChunk) bool {
	b := na.chain[idx]
	if b.isMeta() {
		return false
	}
	s := na.scopeFor(b.Module())
	h := na.headerChain(idx)
	depends := false
	b.forEachUse(func(u ChunkRef, _, noProp, isFilter bool) {
		if depends || !baseChunksEqual(u.base(), qRC.base) {
			return
		}
		uChain := s.resolveUseOrRaw(u)
		if isChainSuffix(qRC.chain, uChain) {
			depends = true
			return
		}
		if !isFilter && !b.IsFile && !noProp && isChainSuffix(uChain, qRC.chain) {
			rNeeded := qRC.chain[:len(qRC.chain)-len(uChain)]
			if s.canPropagateNeeded(b.Ref.base(), h, rNeeded) {
				depends = true
			}
		}
	})
	return depends
}

func (na *nodeAnalysis) dependentBlockIndices(query ChunkRef) []int {
	qRC, err := na.resolveQueryChain(query)
	if err != nil {
		qRC = resolvedChunk{chain: query.Labels, base: query.base()}
	}
	var got []int
	for i := range na.chain {
		if na.isOverridden(i) {
			continue
		}
		if na.blockDepends(i, qRC) {
			got = append(got, i)
		}
	}
	return got
}

func (na *nodeAnalysis) dependentBlocks(query ChunkRef) []Block {
	idxs := na.dependentBlockIndices(query)
	got := make([]Block, len(idxs))
	for i, idx := range idxs {
		got[i] = na.chain[idx]
	}
	return got
}

func (na *nodeAnalysis) dependentBlocksInScope(scopeMod ModulePath, query ChunkRef) []Block {
	qRC, s, err := na.resolveInScope(scopeMod, query)
	if err != nil {
		return nil
	}
	var got []Block
	for _, idx := range s.blockIdxs {
		if na.blockDepends(idx, qRC) {
			got = append(got, na.chain[idx])
		}
	}
	return got
}

func (na *nodeAnalysis) referBlocksInScope(scopeMod ModulePath, item Item) []Block {
	s := na.scopeFor(scopeMod)
	if _, ok := s.definedItems[item.key()]; !ok {
		return nil
	}
	var got []Block
	for _, idx := range s.blockIdxs {
		b := na.chain[idx]
		if carries(b.Items, item) {
			got = append(got, b)
		}
	}
	return got
}

func (na *nodeAnalysis) blocksByHeaderChainIndices(labels []Label) []int {
	var got []int
	for i := range na.chain {
		if na.isOverridden(i) {
			continue
		}
		if chainsEqual(na.headerChain(i), labels) {
			got = append(got, i)
		}
	}
	return got
}

func (na *nodeAnalysis) blocksByHeaderChain(labels []Label) []Block {
	idxs := na.blocksByHeaderChainIndices(labels)
	got := make([]Block, len(idxs))
	for i, idx := range idxs {
		got[i] = na.chain[idx]
	}
	return got
}

func (na *nodeAnalysis) moduleBlockIndices(mod ModulePath, includeSub bool) []int {
	var got []int
	for i, b := range na.chain {
		if na.isOverridden(i) || b.isMeta() {
			continue
		}
		bm := b.Module()
		if includeSub {
			if isModuleAncestorOrSelf(mod, bm) {
				got = append(got, i)
			}
		} else if modulesEqual(bm, mod) {
			got = append(got, i)
		}
	}
	return got
}

func (na *nodeAnalysis) chunkExportedMap() map[string]bool {
	exp := map[string]bool{}
	for i, b := range na.chain {
		if na.isOverridden(i) || b.isMeta() || !b.Exported {
			continue
		}
		if b.IsFile {
			exp[b.Ref.base().key()] = true
			continue
		}
		if len(b.Ref.Labels) == 0 {
			exp[b.Ref.base().key()] = true
		}
		for _, pt := range b.Parts {
			if pt.Ref != nil && pt.Ref.Declare && pt.Ref.Chunk != "" && len(pt.Ref.Labels) == 0 {
				exp[pt.Ref.base().key()] = true
			}
		}
	}
	return exp
}

func (na *nodeAnalysis) specializationChains(only *ChunkRef) [][]Label {
	var chains [][]Label
	note := func(chain []Label, base BaseChunk) {
		if only == nil || baseChunksEqual(base, only.base()) {
			chains = append(chains, chain)
		}
	}
	scopeKeys := make([]string, 0, len(na.scopes))
	for k := range na.scopes {
		scopeKeys = append(scopeKeys, k)
	}
	slices.Sort(scopeKeys)
	for _, sk := range scopeKeys {
		for _, ent := range na.scopes[sk].sortedEntries() {
			note(ent.chain, ent.base)
		}
	}
	for i, b := range na.chain {
		if na.isOverridden(i) || b.isMeta() {
			continue
		}
		note(na.headerChain(i), b.Ref.base())
		s := na.scopeFor(b.Module())
		b.forEachUse(func(u ChunkRef, _, _, _ bool) {
			note(s.resolveUseOrRaw(u), u.base())
		})
	}
	return chains
}

func (na *nodeAnalysis) collectFiles() nodeFileIndex {
	ix := nodeFileIndex{
		byPath:    map[string]scopeFile{},
		conflicts: map[string]error{},
	}
	// Record path conflicts in every scope (not only the root scope).
	scopeKeys := make([]string, 0, len(na.scopes))
	for k := range na.scopes {
		scopeKeys = append(scopeKeys, k)
	}
	slices.Sort(scopeKeys)
	for _, sk := range scopeKeys {
		s := na.scopes[sk]
		if s.fileConflict == nil {
			continue
		}
		sArchive := map[string]bool{}
		sMapping := map[string]bool{}
		for i, b := range na.chain {
			if na.isOverridden(i) || !b.IsFile || !inScope(b.Ref.Module, b.Exported, s.mod, na.modExp) {
				continue
			}
			p := string(b.Path)
			if sArchive[p] || sMapping[p] {
				if ix.conflicts[p] == nil {
					ix.conflicts[p] = fmt.Errorf("conflicting files at path '%s'", p)
				}
			}
			sArchive[p] = true
		}
		for _, m := range na.mappings {
			if !inScope(m.Module, m.Exported, s.mod, na.modExp) {
				continue
			}
			p := m.RelPath
			if sArchive[p] {
				if ix.conflicts[p] == nil {
					ix.conflicts[p] = fmt.Errorf("file '%s' is defined as both an archive file and a mapping", p)
				}
			} else if sMapping[p] {
				if ix.conflicts[p] == nil {
					ix.conflicts[p] = fmt.Errorf("conflicting files at path '%s'", p)
				}
			}
			sMapping[p] = true
		}
	}
	rootScope := na.scopeFor(nil)
	for _, sf := range rootScope.files {
		ix.byPath[sf.path] = sf
		ix.order = append(ix.order, sf.path)
	}
	// Also include un-exported modularized files/mappings; flag disjoint-scope
	// path ambiguity so file:// and delete_file never silently hit the wrong module.
	for i, b := range na.chain {
		if na.isOverridden(i) || !b.IsFile {
			continue
		}
		p := string(b.Path)
		if existing, exists := ix.byPath[p]; !exists {
			ix.byPath[p] = scopeFile{
				module:     b.Ref.Module,
				path:       p,
				executable: b.Executable,
				archive:    true,
				blockIdx:   i,
			}
			ix.order = append(ix.order, p)
		} else if !modulesEqual(existing.module, b.Ref.Module) {
			if ix.conflicts[p] == nil {
				ix.conflicts[p] = fmt.Errorf("file '%s' exists in multiple modules; access it as a modularized chunk", p)
			}
		} else if !existing.archive {
			if ix.conflicts[p] == nil {
				ix.conflicts[p] = fmt.Errorf("file '%s' is defined as both an archive file and a mapping", p)
			}
		}
	}
	for _, m := range na.mappings {
		p := m.RelPath
		if existing, exists := ix.byPath[p]; !exists {
			isDir := m.TrailingSlash
			if !isDir && m.Origin != "" {
				if st, err := os.Stat(m.Origin); err == nil && st.IsDir() {
					isDir = true
				}
			}
			ix.byPath[p] = scopeFile{
				module:   m.Module,
				path:     p,
				mapping:  true,
				dir:      isDir,
				origin:   m.Origin,
				readOnly: m.ReadOnly,
			}
			ix.order = append(ix.order, p)
		} else if !modulesEqual(existing.module, m.Module) {
			if ix.conflicts[p] == nil {
				ix.conflicts[p] = fmt.Errorf("file '%s' exists in multiple modules; access it as a modularized chunk", p)
			}
		} else if existing.archive {
			if ix.conflicts[p] == nil {
				ix.conflicts[p] = fmt.Errorf("file '%s' is defined as both an archive file and a mapping", p)
			}
		}
	}
	return ix
}

func (na *nodeAnalysis) specializationChainsInScope(mod ModulePath, only *ChunkRef) [][]Label {
	s := na.scopeFor(mod)
	var chains [][]Label
	note := func(chain []Label, base BaseChunk) {
		if len(chain) == 0 {
			return
		}
		if only == nil || baseChunksEqual(base, only.base()) {
			chains = append(chains, chain)
		}
	}
	for _, ent := range s.sortedEntries() {
		note(ent.chain, ent.base)
	}
	for _, idx := range s.blockIdxs {
		b := na.chain[idx]
		if b.isMeta() {
			continue
		}
		note(na.headerChain(idx), b.Ref.base())
		if isModuleAncestorOrSelf(b.Module(), mod) {
			bs := na.scopeFor(b.Module())
			b.forEachUse(func(u ChunkRef, _, _, _ bool) {
				note(bs.resolveUseOrRaw(u), u.base())
			})
		}
	}
	return chains
}

func fileResolvedChunk(mod ModulePath, path Name) resolvedChunk {
	return resolvedChunk{base: BaseChunk{Module: mod, Chunk: path}}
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
		if !b.isMeta() {
			continue
		}
		if len(b.Ref.Labels) > 0 {
			return nil, nil, nil, fmt.Errorf("'.meta' cannot be specialized")
		}
		if b.Op != OpSet {
			return nil, nil, nil, fmt.Errorf("'.meta' is paired only with @=")
		}
		text, err := metaTextFromParts(b.Parts)
		if err != nil {
			return nil, nil, nil, err
		}
		m, err := parseMetaJSON(text)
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
		if b.isMeta() && lastMetaIdx[moduleKey(b.Ref.Module)] != i {
			overridden[i] = true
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
		b.forEachUse(func(ref ChunkRef, _, _, _ bool) {
			addRef(ref)
		})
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
		if b.isMeta() || b.Op != OpSet {
			continue
		}
		base := b.Ref.base()
		for prev := 0; prev < i; prev++ {
			if overridden[prev] || chain[prev].IsFile || chain[prev].isMeta() {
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
			if overridden[i] || b.IsFile || b.isMeta() {
				continue
			}
			baseI := b.Ref.base()
			hasLaterSet := false
			for j := i + 1; j < len(chain); j++ {
				bj := chain[j]
				if !overridden[j] && !bj.IsFile && !bj.isMeta() && bj.Op == OpSet && baseChunksEqual(bj.Ref.base(), baseI) {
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
				if overridden[j] || bj.IsFile || bj.isMeta() || bj.Op != OpSet {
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
		if b.isMeta() {
			continue
		}
		n := b.Module()
		found := false
		b.forEachUse(func(r ChunkRef, declare, _, _ bool) {
			if !found && !declare && len(r.Labels) > 0 && modulesEqual(r.Labels[0].Module, n) {
				found = true
			}
		})
		hasOwnCandBlock[i] = found
	}

	overridden, scopes := computeOverridden(chain, mappings, metaOverridden, modExp, fileByBase, allMods, hasOwnCandBlock)

	// Check ordinary chunk vs file/mapping same-name collisions in any module.
	ordByBase := map[string]BaseChunk{}
	for i, b := range chain {
		if b.isMeta() {
			continue
		}
		if !b.IsFile && len(b.Ref.Labels) == 0 {
			base := b.Ref.base()
			ordByBase[base.key()] = base
		}
		if !overridden[i] {
			b.forEachUse(func(r ChunkRef, declare, _, isFilter bool) {
				if !isFilter && declare && len(r.Labels) == 0 {
					base := r.base()
					ordByBase[base.key()] = base
				}
			})
		}
	}
	for k, fb := range fileByBase {
		if _, collision := ordByBase[k]; collision {
			return &nodeAnalysis{
				chain:      chain,
				mappings:   mappings,
				meta:       meta,
				modExp:     modExp,
				fileBases:  fileByBase,
				overridden: overridden,
				scopes:     scopes,
				err:        fmt.Errorf("'%s' is defined as both a file and an ordinary chunk", fb),
			}
		}
	}

	na := &nodeAnalysis{
		chain:      chain,
		mappings:   mappings,
		meta:       meta,
		modExp:     modExp,
		fileBases:  fileByBase,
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
		if overridden[i] || bl.isMeta() {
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
		if overridden[i] || b.isMeta() {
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
			s.recordDeclaredRefs(b, allFileChunks)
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
				break
			}
		}
		s.recordDeclaredRefs(b, allFileChunks)
	}
	for pos, idx := range s.blockIdxs {
		b := chain[idx]
		if b.IsFile || b.isMeta() || len(b.Ref.Labels) > 0 {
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
