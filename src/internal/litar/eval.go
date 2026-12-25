package litar

import (
	"crypto/sha256"
	"fmt"
	"io"
	"strings"
	"sync"
)

var fileCache = struct {
	sync.Mutex
	files map[string]cachedFile
}{files: map[string]cachedFile{}}

type cycleError struct {
	chain []string
}

type frame struct {
	key  string
	name string
}

type Evaluator struct {
	mu        sync.Mutex
	na        *nodeAnalysis
	byBase    map[string][]int
	fileBases map[string]bool
	stack     []frame
	deps      []map[string]dependency
	fuseErr   error
	stderr    io.Writer
	composer  string
	node      string
	fuse      *fuseClient
}

type cachedFile struct {
	text string
	deps map[string]dependency
}

type dependency struct {
	chunk       resolvedChunk
	evalMod     ModulePath
	view        []ViewOp
	isView      bool
	uncacheable bool
	sum         [sha256.Size]byte
}

func (e *cycleError) Error() string {
	return "circular reference " + strings.Join(e.chain, " -> ")
}

func (e *Evaluator) noteErr(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.fuseErr == nil && err != nil {
		e.fuseErr = err
	}
}

func (e *Evaluator) takeFuseErr() error {
	err := e.fuseErr
	e.fuseErr = nil
	return err
}

func (e *Evaluator) Eval(ref ChunkRef, filters []Filter) (string, error) {
	e.mu.Lock()
	defer func() {
		fc := e.fuse
		e.fuse = nil
		e.mu.Unlock()
		if fc != nil {
			fc.close()
		}
	}()
	return e.evalLocked(ref, filters)
}

func (e *Evaluator) evalLocked(ref ChunkRef, filters []Filter) (string, error) {
	if e.na.err != nil {
		return "", e.na.err
	}
	var (
		text    string
		evalMod ModulePath
		err     error
	)
	if ref.Chunk == "" {
		text = ""
		evalMod = nil
	} else {
		rc, _, err := e.na.resolveTopLevel(ref)
		if err != nil {
			return "", err
		}
		text, err = e.expandLocked(rc)
		if err != nil {
			return "", err
		}
		if len(rc.chain) > 0 {
			evalMod = rc.chain[0].Module
		} else {
			evalMod = rc.base.Module
		}
	}
	if len(filters) == 0 {
		return text, nil
	}
	s := e.na.scopeFor(evalMod)
	for _, f := range filters {
		if e.fileBases[f.Ref.base().key()] {
			return "", fmt.Errorf("file '%s' cannot be used as a filter", f.Ref.base())
		}
		fChain, fBase, ok := s.resolveRef(f.Ref)
		if !ok {
			rc, _, rerr := e.na.resolveTopLevel(f.Ref)
			if rerr != nil {
				return "", fmt.Errorf("chunk '%s' is not defined", f.Ref.String())
			}
			fChain, fBase = rc.chain, rc.base
		}
		text, err = e.runSingleFilterLocked(text, resolvedChunk{chain: fChain, base: fBase}, f.View, evalMod)
		if err != nil {
			return "", err
		}
	}
	return text, nil
}

func (e *Evaluator) expandLocked(rc resolvedChunk) (string, error) {
	if !e.isArchiveFile(rc) {
		return e.expandChunkLocked(rc)
	}
	cacheKey := rc.base.key()
	fileCache.Lock()
	cached, ok := fileCache.files[cacheKey]
	fileCache.Unlock()
	if ok && e.unchanged(cached.deps) {
		e.addDeps(cached.deps)
		return cached.text, nil
	}
	return e.expandFileLocked(rc, cacheKey)
}

func (e *Evaluator) expandFileLocked(rc resolvedChunk, cacheKey string) (string, error) {
	e.deps = append(e.deps, map[string]dependency{})
	text, err := e.expandChunkLocked(rc)
	deps := e.deps[len(e.deps)-1]
	e.deps = e.deps[:len(e.deps)-1]
	if err != nil {
		return "", err
	}
	e.addDeps(deps)
	cacheable := true
	for _, dep := range deps {
		if dep.uncacheable {
			cacheable = false
			break
		}
	}
	if cacheable {
		fileCache.Lock()
		fileCache.files[cacheKey] = cachedFile{text: text, deps: deps}
		fileCache.Unlock()
	}
	return text, nil
}

func (e *Evaluator) expandChunkLocked(rc resolvedChunk) (string, error) {
	key := canonicalChunkKey(rc.chain, rc.base)
	name := formatCanonicalChunk(rc.chain, rc.base)
	for i, fr := range e.stack {
		if fr.key == key {
			chain := make([]string, 0, len(e.stack)-i+1)
			for _, older := range e.stack[i:] {
				chain = append(chain, older.name)
			}
			chain = append(chain, name)
			return "", &cycleError{chain: chain}
		}
	}
	e.recordChunk(key, rc)
	e.stack = append(e.stack, frame{key: key, name: name})
	defer func() { e.stack = e.stack[:len(e.stack)-1] }()

	var eff []int
	for _, idx := range e.byBase[rc.base.key()] {
		b := e.na.chain[idx]
		h := e.na.blocks[idx].headerChain
		if !isChainSuffix(h, rc.chain) {
			continue
		}
		if b.Op == OpSet {
			eff = eff[:0]
		}
		eff = append(eff, idx)
	}
	if len(eff) == 0 {
		return "", fmt.Errorf("chunk '%s' is not defined", name)
	}

	var acc string
	for _, idx := range eff {
		b := e.na.chain[idx]
		text, err := e.expandBlock(idx, rc)
		if err != nil {
			return "", err
		}
		switch {
		case b.Op == OpSet:
			acc = text
		case b.EndsLine && acc != "":
			acc += "\n" + text
		default:
			acc += text
		}
	}
	return acc, nil
}

func (e *Evaluator) isArchiveFile(rc resolvedChunk) bool {
	if len(rc.chain) > 0 {
		return false
	}
	return e.fileBases[rc.base.key()]
}

func (e *Evaluator) recording() map[string]dependency {
	if len(e.deps) == 0 {
		return nil
	}
	return e.deps[len(e.deps)-1]
}

func (e *Evaluator) addDeps(deps map[string]dependency) {
	into := e.recording()
	if into == nil {
		return
	}
	for key, dep := range deps {
		into[key] = dep
	}
}

func (e *Evaluator) recordChunk(key string, rc resolvedChunk) {
	if deps := e.recording(); deps != nil {
		deps["chunk "+key] = dependency{chunk: rc, sum: e.chunkSum(rc)}
	}
}

func (e *Evaluator) recordView(evalMod ModulePath, view []ViewOp) {
	deps := e.recording()
	if deps == nil {
		return
	}
	var key strings.Builder
	key.WriteString("view ")
	key.WriteString(moduleKey(evalMod))
	for _, op := range view {
		fmt.Fprintf(&key, " %d:%q", op.Kind, op.Name)
	}
	sum, mapped := e.viewSum(evalMod, view)
	deps[key.String()] = dependency{
		evalMod:     copyModule(evalMod),
		view:        view,
		isView:      true,
		uncacheable: mapped,
		sum:         sum,
	}
}

func (e *Evaluator) unchanged(deps map[string]dependency) bool {
	for _, dep := range deps {
		if dep.uncacheable {
			return false
		}
		var sum [sha256.Size]byte
		if dep.isView {
			var mapped bool
			sum, mapped = e.viewSum(dep.evalMod, dep.view)
			if mapped {
				return false
			}
		} else {
			sum = e.chunkSum(dep.chunk)
		}
		if sum != dep.sum {
			return false
		}
	}
	return true
}

func (e *Evaluator) chunkSum(rc resolvedChunk) [sha256.Size]byte {
	h := sha256.New()
	for _, idx := range e.byBase[rc.base.key()] {
		b := e.na.chain[idx]
		rb := e.na.blocks[idx]
		if isChainSuffix(rb.headerChain, rc.chain) {
			fmt.Fprintf(h, "%d:%s\x00%s\x00", len(b.Raw), b.Raw, canonicalChunkKey(rb.headerChain, b.Ref.base()))
			for pi, pt := range b.Parts {
				if pt.Ref == nil {
					continue
				}
				if pt.Ref.Chunk != "" {
					pr := rb.partRefs[pi]
					fmt.Fprintf(h, "r%d:%s\x00", pi, canonicalChunkKey(pr.chain, pr.base))
				}
				for fi, fr := range rb.partFilters[pi] {
					fmt.Fprintf(h, "pf%d:%d:%s\x00", pi, fi, canonicalChunkKey(fr.chain, fr.base))
				}
			}
			for fi, fr := range rb.blkFilters {
				fmt.Fprintf(h, "bf%d:%s\x00", fi, canonicalChunkKey(fr.chain, fr.base))
			}
		}
	}
	var sum [sha256.Size]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

func (e *Evaluator) viewSum(evalMod ModulePath, view []ViewOp) ([sha256.Size]byte, bool) {
	h := sha256.New()
	files, err := e.na.scopeFor(evalMod).applyView(view)
	if err != nil {
		fmt.Fprintf(h, "error %s\n", err)
	}
	mapped := false
	for _, f := range files {
		if !f.archive {
			mapped = true
		}
		fmt.Fprintf(h, "%q %q %t %t %t %t %q\n", formatModule(f.module), f.path, f.archive, f.executable, f.dir, f.readOnly, f.origin)
	}
	var sum [sha256.Size]byte
	copy(sum[:], h.Sum(nil))
	return sum, mapped
}

func (e *Evaluator) expandBlock(idx int, applied resolvedChunk) (string, error) {
	b := e.na.chain[idx]
	rb := e.na.blocks[idx]
	h := rb.headerChain
	rem := applied.chain[:len(applied.chain)-len(h)]

	evalMod := applied.base.Module
	if len(applied.chain) > 0 {
		evalMod = applied.chain[0].Module
	}

	var sb strings.Builder
	indent, blank := "", true
	for pi, part := range b.Parts {
		if part.Ref == nil {
			sb.WriteString(part.Text)
			indent, blank = continueLine(indent, blank, part.Text)
			continue
		}
		var (
			text string
			err  error
		)
		if part.Ref.Chunk != "" {
			innerRC := rb.partRefs[pi]
			targetChain := innerRC.chain
			if !part.Ref.NoPropagate && len(rem) > 0 {
				targetChain = append(copyChain(rem), innerRC.chain...)
				if hasDuplicateLabel(targetChain) {
					return "", fmt.Errorf("cyclic specialization chain '%s' on chunk '%s'", formatCanonicalChunk(targetChain, innerRC.base), innerRC.base)
				}
			}
			text, err = e.expandLocked(resolvedChunk{chain: targetChain, base: innerRC.base})
			if err != nil {
				return "", err
			}
		}
		if len(part.Ref.Filters) > 0 {
			fRCs := rb.partFilters[pi]
			for fi, f := range part.Ref.Filters {
				text, err = e.runSingleFilterLocked(text, fRCs[fi], f.View, evalMod)
				if err != nil {
					return "", err
				}
			}
		}
		if blank && indent != "" {
			text = indentLines(text, indent)
		}
		blank = false
		sb.WriteString(text)
	}
	text := sb.String()
	for fi, f := range b.Filters {
		var err error
		text, err = e.runSingleFilterLocked(text, rb.blkFilters[fi], f.View, evalMod)
		if err != nil {
			return "", err
		}
	}
	return text, nil
}

func (e *Evaluator) runSingleFilterLocked(text string, fRC resolvedChunk, view []ViewOp, evalMod ModulePath) (string, error) {
	script, err := e.expandLocked(fRC)
	if err != nil {
		return "", err
	}
	e.recordView(evalMod, view)
	filterName := formatCanonicalChunk(fRC.chain, fRC.base)
	e.mu.Unlock()
	out, runErr := executeFilter(e, script, text, filterName, evalMod, view)
	e.mu.Lock()
	if fuse := e.takeFuseErr(); fuse != nil {
		return "", fuse
	}
	if runErr != nil {
		return "", runErr
	}
	return out, nil
}

func (e *Evaluator) readFileChunk(mod ModulePath, path Name) ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	text, err := e.expandLocked(resolvedChunk{base: BaseChunk{Module: mod, Chunk: path}})
	if err != nil {
		if e.fuseErr == nil {
			e.fuseErr = err
		}
		return nil, err
	}
	return []byte(text), nil
}

func (e *Evaluator) setIdentity(composer, node string) {
	if composer != "" {
		if ident, err := identityPath(composer); err == nil {
			composer = ident
		}
	}
	e.composer = composer
	e.node = node
}

func (e *Evaluator) fuseSession() (*fuseClient, error) {
	e.mu.Lock()
	fc := e.fuse
	e.mu.Unlock()
	if fc != nil {
		return fc, nil
	}
	fc, err := connectFuseDaemon()
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	if e.fuse == nil {
		e.fuse = fc
		e.mu.Unlock()
		return fc, nil
	}
	existing := e.fuse
	e.mu.Unlock()
	fc.close()
	return existing, nil
}

func NewEvaluator(chain []Block, mappings []Mapping, stderr io.Writer) *Evaluator {
	if stderr == nil {
		stderr = io.Discard
	}
	na := analyzeNode(chain, mappings)
	byBase := make(map[string][]int, len(chain))
	fileBases := map[string]bool{}
	for i, b := range chain {
		if na.overridden != nil && na.overridden[i] {
			continue
		}
		if b.Ref.Chunk == ".meta" {
			continue
		}
		bk := b.Ref.base().key()
		byBase[bk] = append(byBase[bk], i)
		if b.IsFile {
			fileBases[bk] = true
		}
	}
	return &Evaluator{
		na:        na,
		byBase:    byBase,
		fileBases: fileBases,
		stderr:    stderr,
	}
}

func continueLine(indent string, blank bool, text string) (string, bool) {
	if i := strings.LastIndexByte(text, '\n'); i >= 0 {
		indent, blank, text = "", true, text[i+1:]
	}
	if !blank || strings.Trim(text, " \t") != "" {
		return "", false
	}
	return indent + text, true
}

func indentLines(text, indent string) string {
	var sb strings.Builder
	for {
		i := strings.IndexByte(text, '\n')
		if i < 0 {
			break
		}
		sb.WriteString(text[:i+1])
		text = text[i+1:]
		if text != "" && text[0] != '\n' && text[0] != '\r' {
			sb.WriteString(indent)
		}
	}
	sb.WriteString(text)
	return sb.String()
}
