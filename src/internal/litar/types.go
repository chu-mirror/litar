package litar

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	ViewAdd ViewOpKind = iota
	ViewSub
)

const (
	OpSet Op = '='
	OpAdd Op = '+'
)

type Name string

type ModulePath []Name

type BaseChunk struct {
	Module ModulePath
	Chunk  Name
}

type Label struct {
	Module      ModulePath
	ExplicitMod bool
	Name        Name
}

type ChunkRef struct {
	Labels      []Label
	Module      ModulePath
	ExplicitMod bool
	Chunk       Name // empty only on an invocation with a pipeline
}

type ViewOpKind int

type ViewOp struct {
	Kind ViewOpKind
	Name Name
}

type Filter struct {
	Ref  ChunkRef
	View []ViewOp
}

type Item struct {
	Module      ModulePath
	ExplicitMod bool
	Name        Name
}

type Op byte

type Part struct {
	Text string
	Ref  *Ref // set when this part is a chunk reference
}

type Ref struct {
	ChunkRef
	Filters     []Filter
	NoPropagate bool // set when preceded by @`
	Declare     bool // set when preceded by @!
}

type Block struct {
	Ref      ChunkRef
	Op       Op
	Exported bool // true when closed with @ + whitespace/EOF, false when closed with @.
	Parts    []Part
	Filters  []Filter
	// Items are all items the block carries; Defines are those
	// written after @?, which the block defines. The others it refers to.
	Items   []Item
	Defines []Item
	// EndsLine is set when a line break ended the content.
	// That line break is not content; an @+ block that has it
	// is joined to the text before it with a line break.
	EndsLine  bool
	Comment   string // bytes after the previous expression
	Raw       string // the expression as written, including the end control
	Source    string
	StartLine int
	EndLine   int
	// Set when the expression is @[ or @(.
	IsFile     bool
	Path       Name
	Executable bool
}

type Mapping struct {
	PathSpec      string // as written in composer.json or -m
	Module        ModulePath
	RelPath       string // clean relative file path without trailing /
	TrailingSlash bool
	Exported      bool
	Origin        string // resolved against the composer file
	OriginSpec    string // as written
	// ReadOnly is set on the mappings of the nodes of a ground:
	// filters read a mapped file or directory of the ground but never write it.
	ReadOnly bool
}

type Node struct {
	Name        string
	Archive     string // resolved path
	ArchiveSpec string
	Description string
	Mappings    []Mapping
	// Base is the path from the root down to the direct parent.
	// It is empty for the root.
	Base     []string
	Own      []Block
	Trailing string
}

type World struct {
	Composer    string
	Dir         string // absolute path of the composition directory
	Description string
	Ground      *string // nil when this composer file has no ground
	Nodes       []Node  // ground nodes, then nodes declared in Composer
	localAt     int     // index of the first node declared in Composer
}

type Archive struct {
	Blocks   []Block
	Trailing string
	Source   string
}

func (b Block) Module() ModulePath {
	return b.Ref.module()
}

func (b Block) isMeta() bool {
	return !b.IsFile && b.Ref.Chunk == ".meta"
}

func (b Block) forEachUse(fn func(ref ChunkRef, declare, noProp, isFilter bool)) {
	for _, pt := range b.Parts {
		if pt.Ref == nil {
			continue
		}
		if pt.Ref.Chunk != "" {
			fn(pt.Ref.ChunkRef, pt.Ref.Declare, pt.Ref.NoPropagate, false)
		}
		for _, f := range pt.Ref.Filters {
			fn(f.Ref, false, false, true)
		}
	}
	for _, f := range b.Filters {
		fn(f.Ref, false, false, true)
	}
}

func (l Label) String() string {
	if len(l.Module) == 0 {
		return string(l.Name)
	}
	return formatModule(l.Module) + "@/" + string(l.Name)
}

func (l Label) key() string {
	var b strings.Builder
	b.Grow(32)
	writeNames(&b, l.Module)
	b.WriteByte(0)
	writeLenStr(&b, string(l.Name))
	return b.String()
}

func (c BaseChunk) String() string {
	if len(c.Module) == 0 {
		return string(c.Chunk)
	}
	return formatModule(c.Module) + "@/" + string(c.Chunk)
}

func (c BaseChunk) key() string {
	var b strings.Builder
	b.Grow(48)
	writeNames(&b, c.Module)
	b.WriteByte(0)
	writeLenStr(&b, string(c.Chunk))
	return b.String()
}

func (r ChunkRef) base() BaseChunk {
	return BaseChunk{Module: r.Module, Chunk: r.Chunk}
}

func (r ChunkRef) module() ModulePath {
	if len(r.Labels) > 0 {
		return r.Labels[0].Module
	}
	return r.Module
}

func (r ChunkRef) tail() ChunkRef {
	return ChunkRef{Labels: r.Labels[1:], Module: r.Module, Chunk: r.Chunk}
}

func (r ChunkRef) String() string {
	var b strings.Builder
	for i, label := range r.Labels {
		if i == 0 {
			if len(label.Module) > 0 {
				b.WriteString(formatModule(label.Module))
				b.WriteString("@/")
			}
		} else if !modulesEqual(label.Module, r.Labels[i-1].Module) {
			if len(label.Module) == 0 {
				b.WriteString("@/")
			} else {
				b.WriteString(formatModule(label.Module))
				b.WriteString("@/")
			}
		}
		b.WriteString(string(label.Name))
		b.WriteString("@:")
	}
	if len(r.Module) > 0 {
		b.WriteString(formatModule(r.Module))
		b.WriteString("@/")
	}
	b.WriteString(string(r.Chunk))
	return b.String()
}

func (r ChunkRef) key() string {
	return canonicalChunkKey(r.Labels, r.base())
}

func (it Item) key() string {
	var b strings.Builder
	b.Grow(32)
	writeNames(&b, it.Module)
	b.WriteByte(0)
	writeLenStr(&b, string(it.Name))
	return b.String()
}

func (n Node) path() []string {
	p := make([]string, len(n.Base)+1)
	copy(p, n.Base)
	p[len(n.Base)] = n.Name
	return p
}

func (n Node) pathString() string {
	return formatNodePath(n.path())
}

func labelsEqual(a, b Label) bool {
	return a.Name == b.Name && modulesEqual(a.Module, b.Module)
}

func chainsEqual(a, b []Label) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !labelsEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

func isChainSuffix(suffix, chain []Label) bool {
	if len(suffix) > len(chain) {
		return false
	}
	off := len(chain) - len(suffix)
	for i := range suffix {
		if !labelsEqual(suffix[i], chain[off+i]) {
			return false
		}
	}
	return true
}

func copyChain(ls []Label) []Label {
	if len(ls) == 0 {
		return nil
	}
	out := make([]Label, len(ls))
	for i, l := range ls {
		out[i] = Label{
			Module:      copyModule(l.Module),
			ExplicitMod: l.ExplicitMod,
			Name:        l.Name,
		}
	}
	return out
}

func baseChunksEqual(a, b BaseChunk) bool {
	return a.Chunk == b.Chunk && modulesEqual(a.Module, b.Module)
}

func formatCanonicalChunk(chain []Label, base BaseChunk) string {
	return ChunkRef{Labels: chain, Module: base.Module, Chunk: base.Chunk}.String()
}

func canonicalChunkKey(chain []Label, base BaseChunk) string {
	var b strings.Builder
	b.Grow(64)
	for _, l := range chain {
		writeNames(&b, l.Module)
		b.WriteByte(':')
		writeLenStr(&b, string(l.Name))
		b.WriteByte(',')
	}
	b.WriteByte(0)
	writeNames(&b, base.Module)
	b.WriteByte(0)
	writeLenStr(&b, string(base.Chunk))
	return b.String()
}

func writeLenStr(b *strings.Builder, s string) {
	var num [20]byte
	b.Write(strconv.AppendInt(num[:0], int64(len(s)), 10))
	b.WriteByte(':')
	b.WriteString(s)
}

func writeNames(b *strings.Builder, ns []Name) {
	for _, n := range ns {
		writeLenStr(b, string(n))
		b.WriteByte(',')
	}
}

func modulesEqual(a, b ModulePath) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func isModuleAncestorOrSelf(anc, desc ModulePath) bool {
	if len(anc) > len(desc) {
		return false
	}
	for i := range anc {
		if anc[i] != desc[i] {
			return false
		}
	}
	return true
}

func isRelName(n Name) bool {
	return n == "." || n == ".."
}

func hasRel(m ModulePath) bool {
	for _, n := range m {
		if isRelName(n) {
			return true
		}
	}
	return false
}

func resolveRelModule(base ModulePath, raw ModulePath, leadingRoot bool) (ModulePath, error) {
	var cur ModulePath
	if !leadingRoot && len(raw) > 0 && isRelName(raw[0]) {
		cur = copyModule(base)
	}
	for _, c := range raw {
		switch c {
		case ".":
		case "..":
			if len(cur) == 0 {
				return nil, fmt.Errorf("'..' goes above the root module")
			}
			cur = cur[:len(cur)-1]
		default:
			cur = append(cur, c)
		}
	}
	return cur, nil
}

func copyModule(m ModulePath) ModulePath {
	if len(m) == 0 {
		return nil
	}
	return append(ModulePath(nil), m...)
}

func formatModule(m ModulePath) string {
	if len(m) == 0 {
		return "/"
	}
	parts := make([]string, len(m))
	for i, n := range m {
		parts[i] = string(n)
	}
	return strings.Join(parts, "@/")
}

func formatItem(it Item) string {
	if len(it.Module) == 0 {
		return string(it.Name)
	}
	return formatModule(it.Module) + "@/" + string(it.Name)
}

func sameItem(a, b Item) bool {
	return a.Name == b.Name && modulesEqual(a.Module, b.Module)
}

func namePrefix(path []Name, prefix []Name) bool {
	if len(path) < len(prefix) {
		return false
	}
	for i := range prefix {
		if path[i] != prefix[i] {
			return false
		}
	}
	return true
}

func FormatBlocks(blocks []Block) string {
	var b strings.Builder
	for _, bl := range blocks {
		b.WriteString(bl.Comment)
		b.WriteString(bl.Raw)
	}
	return b.String()
}

func joinLines(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

func nodePath(n Node) []string {
	return n.path()
}

func formatNodePath(p []string) string {
	return strings.Join(p, "/")
}

func samePath(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func hasPathPrefix(path, prefix []string) bool {
	if len(path) < len(prefix) {
		return false
	}
	for i := range prefix {
		if path[i] != prefix[i] {
			return false
		}
	}
	return true
}

func copyPath(p []string) []string {
	if len(p) == 0 {
		return []string{}
	}
	return append([]string{}, p...)
}

func mappingKey(mod ModulePath, relPath string) string {
	var b strings.Builder
	writeNames(&b, mod)
	b.WriteByte(0)
	b.WriteString(relPath)
	return b.String()
}
