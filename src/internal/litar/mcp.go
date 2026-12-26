package litar

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const searchLimit = 100

var fixedResources = []struct {
	name, desc, uri, mime string
}{
	{"compositions", "a list of editable compositions", "list://composition", "application/json"},
}

var resourceTemplates = []struct {
	name, desc, uri, mime string
}{
	{"nodes", "the node tree under the composition", "tree://node/{composition}", "application/json"},
	{"chunks", "the chunk tree organized by modules under the node", "tree://chunk/{composition}/{node}", "application/json"},
	{"items", "the item tree under the node", "tree://item/{composition}/{node}", "application/json"},
	{"files", "the file tree under the node", "tree://file/{composition}/{node}", "application/json"},
	{"node blocks", "the blocks in the node", "blocks://node/{composition}/{node}", "application/json"},
	{"module blocks", "the direct blocks belonging to the module", "blocks://module/{composition}/{node}/{module}", "application/json"},
	{"subtree blocks", "the blocks belonging to the module and its submodules", "blocks://subtree/{composition}/{node}/{module}", "application/json"},
	{"specializations", "the specialization tree under the node", "tree://specialization/{composition}/{node}", "application/json"},
	{"applied blocks", "the blocks applied to the chunk reference", "blocks://apply/{composition}/{node}/{chunk}/{specialization}", "application/json"},
	{"effective blocks", "the effective blocks of the chunk reference", "blocks://effective/{composition}/{node}/{chunk}/{specialization}", "application/json"},
	{"dependent blocks", "the blocks depending on a chunk reference", "blocks://depend/{composition}/{node}/{chunk}/{specialization}", "application/json"},
	{"related blocks", "the blocks carrying the item", "blocks://refer/{composition}/{node}/{item}", "application/json"},
	{"defining blocks", "the blocks defining the item", "blocks://define/{composition}/{node}/{item}", "application/json"},
	{"derived blocks", "the blocks written under exactly the label path", "blocks://specialization/{composition}/{node}/{labels}", "application/json"},
	{"scope", "the module metadata, submodules, mappings, and visible scope", "scope://{composition}/{node}/{module}", "application/json"},
	{"chunk specializations", "the specialization chains for the chunk", "specializations://{composition}/{node}/{chunk}", "application/json"},
	{"file", "the file of the path", "file://{composition}/{node}/{path}", "text/plain"},
}

type agent struct {
	server     *mcp.Server
	mu         sync.Mutex
	worlds     map[string]*World
	order      []string
	subscribed map[string]map[*mcp.ServerSession]bool
}

type importIn struct {
	Path string `json:"path" jsonschema:"path to the composer file or the composition directory"`
}

type createArchiveIn struct {
	Path        string  `json:"path" jsonschema:"directory of the new composition"`
	Ground      *string `json:"ground" jsonschema:"name of the ground composition, a path relative to the new directory starting with . or .., or null"`
	Description string  `json:"description,omitempty" jsonschema:"description of the composition"`
}

type createIn struct {
	Composition string      `json:"composition" jsonschema:"ref of the composition"`
	Name        string      `json:"name" jsonschema:"node name"`
	Archive     string      `json:"archive" jsonschema:"archive path; the file is created empty"`
	Description string      `json:"description" jsonschema:"node description"`
	Base        *string     `json:"base" jsonschema:"ref of the parent node, or null to create the root"`
	Mappings    []mappingIn `json:"mappings,omitempty" jsonschema:"files or directories mapped into the node"`
}

type deleteNodeIn struct {
	Composition string `json:"composition" jsonschema:"ref of the composition"`
	Node        string `json:"node" jsonschema:"ref of the node"`
}

type deleteChunkIn struct {
	Composition string `json:"composition" jsonschema:"ref of the composition"`
	Node        string `json:"node" jsonschema:"ref of the node"`
	Chunk       string `json:"chunk" jsonschema:"ref of the chunk"`
}

type deleteFileIn struct {
	Composition string `json:"composition" jsonschema:"ref of the composition"`
	Node        string `json:"node" jsonschema:"ref of the node"`
	File        string `json:"file" jsonschema:"ref of the file"`
}

type evalIn struct {
	Composition string `json:"composition" jsonschema:"ref of the composition"`
	Node        string `json:"node" jsonschema:"ref of the node"`
	Expression  string `json:"expression" jsonschema:"expression to evaluate"`
	Scope       string `json:"scope,omitempty" jsonschema:"module path defining the evaluation scope (default /)"`
}

type applyIn struct {
	Composition string `json:"composition" jsonschema:"ref of the composition"`
	Node        string `json:"node" jsonschema:"ref of the node"`
	Text        string `json:"text" jsonschema:"block text, with its comment before it"`
	Overrides   string `json:"overrides,omitempty" jsonschema:"ref of a block of the node applied to the same chunk reference; the new block takes its place"`
}

type errString string

type listJSON struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Ref         string `json:"ref"`
}

type treeJSON struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Ref         string     `json:"ref"`
	Kind        string     `json:"kind,omitempty"`
	Exported    bool       `json:"exported,omitempty"`
	FromGround  bool       `json:"fromGround,omitempty"`
	ReadOnly    bool       `json:"readOnly,omitempty"`
	SubTrees    []treeJSON `json:"sub-trees"`
	Leaf        bool       `json:"-"`
}

type nest struct {
	order  []nestEntry
	leaves map[string]bool
	subs   map[string]*nest
}

type nestEntry struct {
	name   string
	module bool
}

type treePlace struct {
	names []string
	leaf  bool
}

type renameIn struct {
	Composition string `json:"composition" jsonschema:"ref of the composition"`
	Node        string `json:"node" jsonschema:"ref of the node"`
	Object      string `json:"object" jsonschema:"ref of a chunk or module of the chunk tree, or of an item or module of the item tree"`
	To          string `json:"to" jsonschema:"new path, such as Module@/chunk"`
}

type filesIn struct {
	Composition string `json:"composition" jsonschema:"ref of the composition"`
	Node        string `json:"node" jsonschema:"ref of the node"`
	Command     string `json:"command" jsonschema:"one rm or mv command, such as mv src/a.c lib/"`
}

type mappingIn struct {
	Path     string `json:"path" jsonschema:"[module@/]path in the node; a directory may end with /"`
	Origin   string `json:"origin" jsonschema:"path of the source file or directory, relative to the composition directory"`
	Exported bool   `json:"exported,omitempty" jsonschema:"whether the mapping is exported from its module"`
}

type mapIn struct {
	Composition string `json:"composition" jsonschema:"ref of the composition"`
	Node        string `json:"node" jsonschema:"ref of the node"`
	mappingIn
}

type blockIn struct {
	Composition string `json:"composition" jsonschema:"ref of the composition"`
	Node        string `json:"node" jsonschema:"ref of the node"`
	Block       string `json:"block" jsonschema:"ref of a block of the node"`
}

type moveIn struct {
	Composition string `json:"composition" jsonschema:"ref of the composition"`
	Node        string `json:"node" jsonschema:"ref of the node"`
	Block       string `json:"block" jsonschema:"ref of a block of the node"`
	To          string `json:"to" jsonschema:"ref of the node that receives the block"`
}

type blockHeaderJSON struct {
	Chunk  string   `json:"chunk"`
	Spec   string   `json:"spec"`
	Labels []string `json:"labels,omitempty"`
	Full   string   `json:"full"`
	IsFile bool     `json:"isFile,omitempty"`
	UsedBy int      `json:"usedBy,omitempty"`
}

type blockRefJSON struct {
	Chunk       string   `json:"chunk"`
	Spec        string   `json:"spec"`
	Labels      []string `json:"labels,omitempty"`
	Full        string   `json:"full"`
	IsFile      bool     `json:"isFile,omitempty"`
	IsFilter    bool     `json:"isFilter,omitempty"`
	Declare     bool     `json:"declare,omitempty"`
	NoPropagate bool     `json:"noPropagate,omitempty"`
}

type blockItemJSON struct {
	Name        string `json:"name"`
	Module      string `json:"module"`
	Full        string `json:"full"`
	Ref         string `json:"ref"`
	Defines     bool   `json:"defines,omitempty"`
	Description string `json:"description,omitempty"`
}

type blockJSON struct {
	Ref      string           `json:"ref"`
	Node     string           `json:"node,omitempty"`
	ReadOnly bool             `json:"readOnly,omitempty"`
	Module   string           `json:"module,omitempty"`
	Exported bool             `json:"exported"`
	Header   *blockHeaderJSON `json:"header,omitempty"`
	Refs     []blockRefJSON   `json:"refs,omitempty"`
	Items    []blockItemJSON  `json:"items,omitempty"`
	Comment  string           `json:"comment,omitempty"`
	Text     string           `json:"text"`
}

type scopeModuleJSON struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	Ref         string `json:"ref"`
	Description string `json:"description,omitempty"`
	Exported    bool   `json:"exported,omitempty"`
	FromGround  bool   `json:"fromGround,omitempty"`
	ReadOnly    bool   `json:"readOnly,omitempty"`
	BlockCount  int    `json:"blockCount,omitempty"`
	ItemCount   int    `json:"itemCount,omitempty"`
}

type scopeMappingJSON struct {
	Path     string `json:"path"`
	PathSpec string `json:"pathSpec"`
	Origin   string `json:"origin"`
	Node     string `json:"node,omitempty"`
	Dir      bool   `json:"dir,omitempty"`
	Exported bool   `json:"exported,omitempty"`
	ReadOnly bool   `json:"readOnly,omitempty"`
	Ref      string `json:"ref"`
}

type scopeFileJSON struct {
	Path       string `json:"path"`
	Module     string `json:"module"`
	Kind       string `json:"kind"`
	Dir        bool   `json:"dir,omitempty"`
	Executable bool   `json:"executable,omitempty"`
	FromGround bool   `json:"fromGround,omitempty"`
	ReadOnly   bool   `json:"readOnly,omitempty"`
	Ref        string `json:"ref"`
}

type scopeChunkJSON struct {
	Name     string `json:"name"`
	Module   string `json:"module"`
	Full     string `json:"full"`
	Ref      string `json:"ref"`
	Kind     string `json:"kind,omitempty"`
	Exported bool   `json:"exported,omitempty"`
}

type scopeItemJSON struct {
	Name        string `json:"name"`
	Module      string `json:"module"`
	Full        string `json:"full"`
	Ref         string `json:"ref"`
	Description string `json:"description,omitempty"`
	FromGround  bool   `json:"fromGround,omitempty"`
}

type scopeJSON struct {
	Module            string             `json:"module"`
	Ref               string             `json:"ref"`
	Description       string             `json:"description"`
	Exported          bool               `json:"exported"`
	BlockCount        int                `json:"blockCount,omitempty"`
	SubtreeBlockCount int                `json:"subtreeBlockCount,omitempty"`
	Submodules        []scopeModuleJSON  `json:"submodules"`
	Mappings          []scopeMappingJSON `json:"mappings"`
	OwnChunks         []scopeChunkJSON   `json:"ownChunks,omitempty"`
	OwnSpecs          []specEntryJSON    `json:"ownSpecs,omitempty"`
	DefinedItems      []scopeItemJSON    `json:"definedItems,omitempty"`
	VisibleFiles      []scopeFileJSON    `json:"visibleFiles"`
	VisibleChunks     []scopeChunkJSON   `json:"visibleChunks"`
	VisibleItems      []scopeItemJSON    `json:"visibleItems"`
	VisibleSpecs      []specEntryJSON    `json:"visibleSpecs"`
}

type specEntryJSON struct {
	Labels     []string `json:"labels"`
	Text       string   `json:"text"`
	Ref        string   `json:"ref"`
	FromGround bool     `json:"fromGround,omitempty"`
}

type chunkInfoJSON struct {
	Name            string          `json:"name"`
	Module          string          `json:"module"`
	Full            string          `json:"full"`
	Ref             string          `json:"ref"`
	Kind            string          `json:"kind"`
	Exported        bool            `json:"exported"`
	Specializations []specEntryJSON `json:"specializations"`
}

type describeIn struct {
	Composition string `json:"composition" jsonschema:"ref of the composition"`
	Node        string `json:"node,omitempty" jsonschema:"ref of the node; leave it out to describe the composition"`
	Description string `json:"description" jsonschema:"new description"`
}

type searchIn struct {
	Composition string `json:"composition" jsonschema:"ref of the composition"`
	Node        string `json:"node" jsonschema:"ref of the node"`
	Text        string `json:"text" jsonschema:"string to find in the comments and texts of the blocks"`
	Scope       string `json:"scope,omitempty" jsonschema:"module path restricting search to its visible scope; omit to search all blocks"`
}

func (a *agent) serve(ctx context.Context) error {
	return a.server.Run(ctx, &mcp.StdioTransport{})
}

func (a *agent) addWorldLocked(w *World) {
	if _, ok := a.worlds[w.Dir]; !ok {
		a.order = append(a.order, w.Dir)
	}
	a.worlds[w.Dir] = w
}

func (a *agent) addWorld(w *World) {
	a.mu.Lock()
	a.addWorldLocked(w)
	a.mu.Unlock()
}

func (a *agent) useWorld(w *World) (*mcp.CallToolResult, any, error) {
	a.addWorld(w)
	a.refresh()
	return toolText(compositionRef(w))
}

func (a *agent) compositions() []*World {
	out := make([]*World, 0, len(a.order))
	for _, dir := range a.order {
		if w := a.worlds[dir]; w != nil {
			out = append(out, w)
		}
	}
	return out
}

func (a *agent) importComposition(ctx context.Context, _ *mcp.CallToolRequest, in importIn) (*mcp.CallToolResult, any, error) {
	if in.Path == "" {
		return toolErr(errString("missing path"))
	}
	w, err := SpecifyComposer(in.Path)
	if err != nil {
		return toolErr(err)
	}
	return a.useWorld(w)
}

func (a *agent) createComposition(ctx context.Context, _ *mcp.CallToolRequest, in createArchiveIn) (*mcp.CallToolResult, any, error) {
	if in.Path == "" {
		return toolErr(errString("missing path"))
	}
	ground := ""
	if in.Ground != nil {
		ground = *in.Ground
	}
	w, err := CreateComposedArchive(in.Path, ground)
	if err != nil {
		return toolErr(err)
	}
	if in.Description != "" {
		if err := w.Describe("", in.Description); err != nil {
			return toolErr(err)
		}
	}
	return a.useWorld(w)
}

func (e errString) Error() string { return string(e) }

func (a *agent) createNode(ctx context.Context, _ *mcp.CallToolRequest, in createIn) (*mcp.CallToolResult, any, error) {
	a.mu.Lock()
	ref, err := a.createNodeLocked(in)
	a.mu.Unlock()
	if err != nil {
		return toolErr(err)
	}
	a.refresh()
	return toolText(ref)
}

func (a *agent) deleteNode(ctx context.Context, _ *mcp.CallToolRequest, in deleteNodeIn) (*mcp.CallToolResult, any, error) {
	a.mu.Lock()
	w, n, err := a.worldNode(in.Composition, in.Node)
	if err != nil {
		a.mu.Unlock()
		return toolErr(err)
	}
	if err := w.DeleteNode(n.pathString()); err != nil {
		a.mu.Unlock()
		return toolErr(err)
	}
	a.mu.Unlock()
	a.refresh()
	return toolText(in.Node)
}

func (a *agent) deleteChunk(ctx context.Context, _ *mcp.CallToolRequest, in deleteChunkIn) (*mcp.CallToolResult, any, error) {
	a.mu.Lock()
	w, n, err := a.worldNode(in.Composition, in.Node)
	if err != nil {
		a.mu.Unlock()
		return toolErr(err)
	}
	chain, maps, err := w.chainAndMappings(n)
	if err != nil {
		a.mu.Unlock()
		return toolErr(err)
	}
	ref, err := chunkByRef(chain, maps, in.Chunk)
	if err != nil {
		a.mu.Unlock()
		return toolErr(err)
	}
	if err := w.DeleteChunkAll(n.pathString(), ref.base()); err != nil {
		a.mu.Unlock()
		return toolErr(err)
	}
	a.mu.Unlock()
	a.refresh()
	return toolText(in.Chunk)
}

func (a *agent) deleteFile(ctx context.Context, _ *mcp.CallToolRequest, in deleteFileIn) (*mcp.CallToolResult, any, error) {
	a.mu.Lock()
	w, n, err := a.worldNode(in.Composition, in.Node)
	if err != nil {
		a.mu.Unlock()
		return toolErr(err)
	}
	chain, maps, err := w.chainAndMappings(n)
	if err != nil {
		a.mu.Unlock()
		return toolErr(err)
	}
	sf, err := fileEntryByRef(chain, maps, in.File)
	if err != nil {
		a.mu.Unlock()
		return toolErr(err)
	}
	if err := w.DeleteFile(n.pathString(), sf.fileModule(), sf.filePath()); err != nil {
		a.mu.Unlock()
		return toolErr(err)
	}
	a.mu.Unlock()
	a.refresh()
	return toolText(in.File)
}

func (a *agent) evaluate(ctx context.Context, _ *mcp.CallToolRequest, in evalIn) (*mcp.CallToolResult, any, error) {
	var scopeMod ModulePath
	if in.Scope != "" {
		var err error
		scopeMod, err = ParseModulePath(in.Scope)
		if err != nil {
			return toolErr(err)
		}
	}
	ref, filters, err := ParsePrintInScope(in.Expression, scopeMod)
	if err != nil {
		return toolErr(err)
	}
	a.mu.Lock()
	w, n, err := a.worldNode(in.Composition, in.Node)
	if err != nil {
		a.mu.Unlock()
		return toolErr(err)
	}
	composer := w.Composer
	node := n.pathString()
	chain, maps, err := w.chainAndMappings(n)
	a.mu.Unlock()
	if err != nil {
		return toolErr(err)
	}
	text, err := evalReportingInScope(composer, node, chain, maps, scopeMod, ref, filters)
	if err != nil {
		return toolErr(err)
	}
	return toolText(text)
}

func (a *agent) applyBlock(ctx context.Context, _ *mcp.CallToolRequest, in applyIn) (*mcp.CallToolResult, any, error) {
	arch, err := ParseArchive([]byte(in.Text), "")
	if err != nil {
		return toolErr(err)
	}
	a.mu.Lock()
	w, n, err := a.worldNode(in.Composition, in.Node)
	switch {
	case err != nil:
	case in.Overrides == "":
		err = w.ApplyBlock(n.pathString(), in.Text)
	default:
		err = w.OverrideBlock(n.pathString(), in.Overrides, in.Text)
	}
	a.mu.Unlock()
	if err != nil {
		return toolErr(err)
	}
	a.refresh()
	refs := make([]string, len(arch.Blocks))
	for i, b := range arch.Blocks {
		refs[i] = blockRef(b)
	}
	return toolText(strings.Join(refs, "\n"))
}

func (a *agent) worldNode(composition, node string) (*World, *Node, error) {
	w, err := a.compositionByRef(composition)
	if err != nil {
		return nil, nil, err
	}
	n, err := nodeByRef(w, node)
	if err != nil {
		return nil, nil, err
	}
	return w, n, nil
}

func (a *agent) handle(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	text, mime, blob, err := a.render(req.Params.URI)
	if err != nil {
		return nil, err
	}
	contents := &mcp.ResourceContents{URI: req.Params.URI, MIMEType: mime}
	if blob != nil {
		contents.Blob = blob
	} else {
		contents.Text = text
	}
	return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{contents}}, nil
}

func (a *agent) refresh() {
	a.mu.Lock()
	if len(a.subscribed) == 0 {
		a.mu.Unlock()
		return
	}
	live := map[*mcp.ServerSession]bool{}
	for s := range a.server.Sessions() {
		live[s] = true
	}
	uris := make([]string, 0, len(a.subscribed))
	for u, sessions := range a.subscribed {
		for s := range sessions {
			if !live[s] {
				delete(sessions, s)
			}
		}
		if len(sessions) == 0 {
			delete(a.subscribed, u)
			continue
		}
		uris = append(uris, u)
	}
	a.mu.Unlock()
	if len(uris) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		for _, u := range uris {
			_ = a.server.ResourceUpdated(ctx, &mcp.ResourceUpdatedNotificationParams{URI: u})
		}
	}()
}

func (a *agent) render(uri string) (text, mime string, blob []byte, err error) {
	mime = mimeOf(uri)
	switch {
	case uri == "list://composition":
		raw, err := json.Marshal(a.compositionList())
		if err != nil {
			return "", "", nil, err
		}
		return string(raw), mime, nil, nil
	case strings.HasPrefix(uri, "tree://node/"):
		w, _, err := a.refParts(strings.TrimPrefix(uri, "tree://node/"), 1)
		if err != nil {
			return "", "", nil, err
		}
		raw, err := json.Marshal(nodeTree(w))
		if err != nil {
			return "", "", nil, err
		}
		return string(raw), mime, nil, nil
	case strings.HasPrefix(uri, "tree://chunk/"):
		return a.renderChunkTree(uri)
	case strings.HasPrefix(uri, "tree://item/"):
		return a.renderTree(uri, "tree://item/", itemTree)
	case strings.HasPrefix(uri, "tree://file/"):
		return a.renderTree(uri, "tree://file/", fileTree)
	case strings.HasPrefix(uri, "tree://specialization/"):
		return a.renderTree(uri, "tree://specialization/", labelTree)
	case strings.HasPrefix(uri, "blocks://"):
		return a.renderBlocks(uri, mime)
	case strings.HasPrefix(uri, "scope://"):
		return a.renderScope(uri, mime)
	case strings.HasPrefix(uri, "specializations://"):
		return a.renderSpecializations(uri, mime)
	case strings.HasPrefix(uri, "file://"):
		return a.renderFile(uri, mime)
	default:
		return "", "", nil, errString("unknown resource")
	}
}

func (a *agent) compositionList() []listJSON {
	comps := a.compositions()
	out := make([]listJSON, 0, len(comps))
	for _, w := range comps {
		out = append(out, listJSON{
			Name:        w.Dir,
			Description: w.Description,
			Ref:         compositionRef(w),
		})
	}
	return out
}

func (a *agent) nodeChain(w *World, ref string) ([]Block, []Mapping, error) {
	n, err := nodeByRef(w, ref)
	if err != nil {
		return nil, nil, err
	}
	return w.chainAndMappings(n)
}

func (a *agent) renderTree(uri, prefix string, build func([]Block, []Mapping) (treeJSON, error)) (string, string, []byte, error) {
	w, refs, err := a.refParts(strings.TrimPrefix(uri, prefix), 2)
	if err != nil {
		return "", "", nil, err
	}
	chain, maps, err := a.nodeChain(w, refs[1])
	if err != nil {
		return "", "", nil, err
	}
	tree, err := build(chain, maps)
	if err != nil {
		return "", "", nil, err
	}
	raw, err := json.Marshal(tree)
	if err != nil {
		return "", "", nil, err
	}
	return string(raw), mimeOf(uri), nil, nil
}

func (a *agent) renderBlocks(uri, mime string) (string, string, []byte, error) {
	kind, rest, _ := strings.Cut(strings.TrimPrefix(uri, "blocks://"), "/")
	count := map[string]int{
		"node": 2, "module": 3, "subtree": 3, "refer": 3, "define": 3, "specialization": 3,
		"apply": 4, "effective": 4, "depend": 4,
	}[kind]
	if count == 0 {
		return "", "", nil, errString("unknown resource")
	}
	w, refs, err := a.refParts(rest, count)
	if err != nil {
		return "", "", nil, err
	}
	node, err := nodeByRef(w, refs[1])
	if err != nil {
		return "", "", nil, err
	}
	chain, maps, err := w.chainAndMappings(node)
	if err != nil {
		return "", "", nil, err
	}
	na := analyzeNode(chain, maps)
	var idxs []int
	if kind == "node" {
		start := len(chain) - len(node.Own)
		idxs = make([]int, len(node.Own))
		for i := range node.Own {
			idxs[i] = start + i
		}
	} else {
		idxs, err = selectBlockIndices(kind, na, refs[2:])
		if err != nil {
			return "", "", nil, err
		}
	}
	raw, err := json.Marshal(blockListFromIndices(w, node, na, idxs))
	if err != nil {
		return "", "", nil, err
	}
	return string(raw), mime, nil, nil
}

func (a *agent) renderScope(uri, mime string) (string, string, []byte, error) {
	w, refs, err := a.refParts(strings.TrimPrefix(uri, "scope://"), 3)
	if err != nil {
		return "", "", nil, err
	}
	node, err := nodeByRef(w, refs[1])
	if err != nil {
		return "", "", nil, err
	}
	chain, maps, err := w.chainAndMappings(node)
	if err != nil {
		return "", "", nil, err
	}
	if _, err := describeModules(chain); err != nil {
		return "", "", nil, err
	}
	na := analyzeNode(chain, maps)
	mod, err := moduleByRef(na, refs[2])
	if err != nil {
		return "", "", nil, err
	}
	raw, err := json.Marshal(buildScopeJSON(w, node, na, mod))
	if err != nil {
		return "", "", nil, err
	}
	return string(raw), mime, nil, nil
}

func (a *agent) renderSpecializations(uri, mime string) (string, string, []byte, error) {
	w, refs, err := a.refParts(strings.TrimPrefix(uri, "specializations://"), 3)
	if err != nil {
		return "", "", nil, err
	}
	chain, maps, err := a.nodeChain(w, refs[1])
	if err != nil {
		return "", "", nil, err
	}
	if _, err := describeModules(chain); err != nil {
		return "", "", nil, err
	}
	na := analyzeNode(chain, maps)
	ref, err := chunkByRefFromAnalysis(na, refs[2])
	if err != nil {
		return "", "", nil, err
	}
	raw, err := json.Marshal(buildChunkInfoJSON(na, ref))
	if err != nil {
		return "", "", nil, err
	}
	return string(raw), mime, nil, nil
}

func (a *agent) renderFile(uri, mime string) (string, string, []byte, error) {
	w, refs, err := a.refParts(strings.TrimPrefix(uri, "file://"), 3)
	if err != nil {
		return "", "", nil, err
	}
	n, err := nodeByRef(w, refs[1])
	if err != nil {
		return "", "", nil, err
	}
	chain, maps, err := w.chainAndMappings(n)
	if err != nil {
		return "", "", nil, err
	}
	sf, err := fileEntryByRef(chain, maps, refs[2])
	if err != nil {
		return "", "", nil, err
	}
	if sf.isDir() {
		return "", "", nil, errString("file '" + sf.filePath() + "' is not defined")
	}
	var data []byte
	if sf.isMapping() {
		data, err = readOrigin(sf.fileOrigin())
		if err != nil {
			return "", "", nil, err
		}
	} else {
		composer := w.Composer
		node := n.pathString()
		target := ChunkRef{Module: sf.fileModule(), Chunk: Name(sf.filePath())}
		a.mu.Unlock()
		text, err := evalReportingInScope(composer, node, chain, maps, sf.fileModule(), target, nil)
		a.mu.Lock()
		if err != nil {
			return "", "", nil, err
		}
		data = []byte(text)
	}
	if utf8.Valid(data) {
		return string(data), mime, nil, nil
	}
	return "", "application/octet-stream", data, nil
}

func (n *nest) addLeaf(name string) {
	if n.leaves[name] {
		return
	}
	n.leaves[name] = true
	n.order = append(n.order, nestEntry{name: name})
}

func (n *nest) addSub(name string) *nest {
	if s := n.subs[name]; s != nil {
		return s
	}
	s := newNest()
	n.subs[name] = s
	n.order = append(n.order, nestEntry{name: name, module: true})
	return s
}

func (n *nest) treeWith(name, desc string, path []Name, nodeDesc func([]Name) string, leafDesc func([]Name, string) string) treeJSON {
	t := treeJSON{Name: name, Description: desc, SubTrees: emptySub()}
	for _, e := range n.order {
		if e.module {
			sub := append(append([]Name(nil), path...), Name(e.name))
			d := ""
			if nodeDesc != nil {
				d = nodeDesc(sub)
			}
			t.SubTrees = append(t.SubTrees, n.subs[e.name].treeWith(e.name, d, sub, nodeDesc, leafDesc))
		} else {
			d := ""
			if leafDesc != nil {
				d = leafDesc(path, e.name)
			}
			t.SubTrees = append(t.SubTrees, treeJSON{
				Name:        e.name,
				Description: d,
				SubTrees:    emptySub(),
				Leaf:        true,
			})
		}
	}
	return t
}

func (a *agent) rename(ctx context.Context, _ *mcp.CallToolRequest, in renameIn) (*mcp.CallToolResult, any, error) {
	to, err := ParseModulePath(in.To)
	if err != nil {
		return toolErr(err)
	}
	a.mu.Lock()
	from, err := a.renameLocked(in, to)
	a.mu.Unlock()
	if err != nil {
		return toolErr(err)
	}
	a.refresh()
	return toolText(from + " -> " + in.To)
}

func (a *agent) operateFiles(ctx context.Context, _ *mcp.CallToolRequest, in filesIn) (*mcp.CallToolResult, any, error) {
	a.mu.Lock()
	w, n, err := a.worldNode(in.Composition, in.Node)
	var report string
	if err == nil {
		report, err = w.OperateFiles(n.pathString(), in.Command)
	}
	a.mu.Unlock()
	if err != nil {
		return toolErr(err)
	}
	a.refresh()
	return toolText(report)
}

func (a *agent) compositionByRef(ref string) (*World, error) {
	for _, w := range a.compositions() {
		if compositionRef(w) == ref {
			return w, nil
		}
	}
	return nil, fmt.Errorf("unknown composition '%s'", ref)
}

func (a *agent) createNodeLocked(in createIn) (string, error) {
	w, err := a.compositionByRef(in.Composition)
	if err != nil {
		return "", err
	}
	var base []string
	if in.Base != nil {
		parent, err := nodeByRef(w, *in.Base)
		if err != nil {
			return "", err
		}
		base = parent.path()
	}
	if err := w.CreateNode(in.Name, in.Archive, in.Description, base); err != nil {
		return "", err
	}
	path := formatNodePath(append(base, in.Name))
	for _, m := range in.Mappings {
		if err := w.MapFile(path, m.Path, m.Origin, m.Exported); err != nil {
			_ = w.DeleteNode(path)
			return "", err
		}
	}
	return refOf("node", append(base, in.Name)...), nil
}

func (a *agent) mapFile(ctx context.Context, _ *mcp.CallToolRequest, in mapIn) (*mcp.CallToolResult, any, error) {
	a.mu.Lock()
	w, n, err := a.worldNode(in.Composition, in.Node)
	if err == nil {
		err = w.MapFile(n.pathString(), in.Path, in.Origin, in.Exported)
	}
	a.mu.Unlock()
	if err != nil {
		return toolErr(err)
	}
	a.refresh()
	return toolText(in.Path)
}

func (a *agent) deleteBlock(ctx context.Context, _ *mcp.CallToolRequest, in blockIn) (*mcp.CallToolResult, any, error) {
	a.mu.Lock()
	w, n, err := a.worldNode(in.Composition, in.Node)
	if err == nil {
		err = w.DeleteBlock(n.pathString(), in.Block)
	}
	a.mu.Unlock()
	if err != nil {
		return toolErr(err)
	}
	a.refresh()
	return toolText(in.Block)
}

func (a *agent) moveBlock(ctx context.Context, _ *mcp.CallToolRequest, in moveIn) (*mcp.CallToolResult, any, error) {
	a.mu.Lock()
	w, n, err := a.worldNode(in.Composition, in.Node)
	var to *Node
	if err == nil {
		to, err = nodeByRef(w, in.To)
	}
	if err == nil {
		err = w.MoveBlock(n.pathString(), in.Block, to.pathString())
	}
	a.mu.Unlock()
	if err != nil {
		return toolErr(err)
	}
	a.refresh()
	return toolText(in.Block)
}

func (a *agent) refParts(rest string, n int) (*World, []string, error) {
	refs := strings.Split(rest, "/")
	if rest == "" || len(refs) != n {
		return nil, nil, errString("unknown resource")
	}
	w, err := a.compositionByRef(refs[0])
	if err != nil {
		return nil, nil, err
	}
	return w, refs, nil
}

func (a *agent) renameLocked(in renameIn, to ModulePath) (string, error) {
	w, n, err := a.worldNode(in.Composition, in.Node)
	if err != nil {
		return "", err
	}
	chain, maps, err := w.chainAndMappings(n)
	if err != nil {
		return "", err
	}
	na := analyzeNode(chain, maps)
	trees := []struct {
		tree  treeJSON
		items bool
	}{
		{chunkCatalog(na), false},
		{itemTreeWith(chain, nil), true},
	}
	for _, entry := range trees {
		if place, ok := indexTree(entry.tree, false)[in.Object]; ok && len(place.names) > 0 {
			from := toNames(place.names)
			r := newRenaming(from, to, !place.leaf, entry.items)
			return formatModule(ModulePath(from)), w.Rename(n.pathString(), r)
		}
	}
	return "", fmt.Errorf("unknown object '%s'", in.Object)
}

func (a *agent) describe(ctx context.Context, _ *mcp.CallToolRequest, in describeIn) (*mcp.CallToolResult, any, error) {
	a.mu.Lock()
	w, err := a.compositionByRef(in.Composition)
	name, described := "", in.Composition
	if err == nil && in.Node != "" {
		var n *Node
		if n, err = nodeByRef(w, in.Node); err == nil {
			name, described = n.pathString(), in.Node
		}
	}
	if err == nil {
		err = w.Describe(name, in.Description)
	}
	a.mu.Unlock()
	if err != nil {
		return toolErr(err)
	}
	a.refresh()
	return toolText(described)
}

func (a *agent) searchBlocks(ctx context.Context, _ *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, any, error) {
	if in.Text == "" {
		return toolErr(errString("the text to search for is empty"))
	}
	var (
		scopeMod ModulePath
		hasScope bool
		parseErr error
	)
	if in.Scope != "" {
		hasScope = true
		scopeMod, parseErr = ParseModulePath(in.Scope)
		if parseErr != nil {
			return toolErr(parseErr)
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	w, n, err := a.worldNode(in.Composition, in.Node)
	if err != nil {
		return toolErr(err)
	}
	chain, maps, err := w.chainAndMappings(n)
	if err != nil {
		return toolErr(err)
	}
	na := analyzeNode(chain, maps)
	var idxs []int
	for i, b := range chain {
		if na.isOverridden(i) {
			continue
		}
		if hasScope && !inScope(b.Module(), b.Exported, scopeMod, na.modExp) {
			continue
		}
		if strings.Contains(b.Comment, in.Text) || strings.Contains(b.Raw, in.Text) {
			idxs = append(idxs, i)
		}
	}
	if len(idxs) > searchLimit {
		return toolErr(fmt.Errorf("%d blocks contain '%s'; search for a longer string", len(idxs), in.Text))
	}
	raw, err := json.Marshal(blockListFromIndices(w, n, na, idxs))
	if err != nil {
		return toolErr(err)
	}
	return toolText(string(raw))
}

func (a *agent) renderChunkTree(uri string) (string, string, []byte, error) {
	w, refs, err := a.refParts(strings.TrimPrefix(uri, "tree://chunk/"), 2)
	if err != nil {
		return "", "", nil, err
	}
	n, err := nodeByRef(w, refs[1])
	if err != nil {
		return "", "", nil, err
	}
	chain, maps, err := w.chainAndMappings(n)
	if err != nil {
		return "", "", nil, err
	}
	if _, err := describeModules(chain); err != nil {
		return "", "", nil, err
	}
	tree := buildChunkTreeWithGround(analyzeNode(chain, maps), false, groundBlockCount(w, n))
	raw, err := json.Marshal(tree)
	if err != nil {
		return "", "", nil, err
	}
	return string(raw), mimeOf(uri), nil, nil
}

func newAgent() *agent {
	a := &agent{
		worlds:     map[string]*World{},
		subscribed: map[string]map[*mcp.ServerSession]bool{},
	}
	a.server = mcp.NewServer(
		&mcp.Implementation{Name: "litar", Version: "0.1.0"},
		&mcp.ServerOptions{
			SubscribeHandler: func(_ context.Context, req *mcp.SubscribeRequest) error {
				a.mu.Lock()
				sessions := a.subscribed[req.Params.URI]
				if sessions == nil {
					sessions = map[*mcp.ServerSession]bool{}
					a.subscribed[req.Params.URI] = sessions
				}
				sessions[req.Session] = true
				a.mu.Unlock()
				return nil
			},
			UnsubscribeHandler: func(_ context.Context, req *mcp.UnsubscribeRequest) error {
				a.mu.Lock()
				if sessions := a.subscribed[req.Params.URI]; sessions != nil {
					delete(sessions, req.Session)
					if len(sessions) == 0 {
						delete(a.subscribed, req.Params.URI)
					}
				}
				a.mu.Unlock()
				return nil
			},
			Capabilities: &mcp.ServerCapabilities{
				Tools:     &mcp.ToolCapabilities{ListChanged: true},
				Resources: &mcp.ResourceCapabilities{ListChanged: true, Subscribe: true},
			},
		},
	)
	mcp.AddTool(a.server, &mcp.Tool{
		Name:        "import_composition",
		Description: "Import an existing composition.",
	}, a.importComposition)
	mcp.AddTool(a.server, &mcp.Tool{
		Name:        "create_composition",
		Description: "Create a new composition, and import it. Specify a ground, or leave the ground as null.",
		InputSchema: nullableStringSchema[createArchiveIn]("ground"),
	}, a.createComposition)
	mcp.AddTool(a.server, &mcp.Tool{
		Name:        "create_node",
		Description: "Create a new node. The corresponding archive file is created empty and must not already exist. A null base creates the root. Mappings can be specified.",
		InputSchema: plainArrays(nullableStringSchema[createIn]("base")),
	}, a.createNode)
	mcp.AddTool(a.server, &mcp.Tool{
		Name:        "map_file",
		Description: "Map a file or a directory outside the archives into a node. The rm of operate_files removes a mapping.",
		InputSchema: plainArrays(inputSchema[mapIn]()),
	}, a.mapFile)
	mcp.AddTool(a.server, &mcp.Tool{
		Name:        "delete_node",
		Description: "Delete a node and every node based on it, and delete their archive files.",
	}, a.deleteNode)
	mcp.AddTool(a.server, &mcp.Tool{
		Name:        "delete_chunk",
		Description: "Delete a chunk. All applied blocks are deleted.",
	}, a.deleteChunk)
	mcp.AddTool(a.server, &mcp.Tool{
		Name:        "delete_file",
		Description: "Delete a file. All applied blocks are deleted.",
	}, a.deleteFile)
	mcp.AddTool(a.server, &mcp.Tool{
		Name:        "evaluate_expression",
		Description: "Evaluate the content of an expression.",
	}, a.evaluate)
	mcp.AddTool(a.server, &mcp.Tool{
		Name:        "apply_block",
		Description: "Apply a block to a node. Cannot apply a block to a node in the ground archive. With overrides, the block takes the place of a block applied to the same chunk reference. Returns the refs of the applied blocks.",
	}, a.applyBlock)
	mcp.AddTool(a.server, &mcp.Tool{
		Name:        "delete_block",
		Description: "Delete a block of a node.",
	}, a.deleteBlock)
	mcp.AddTool(a.server, &mcp.Tool{
		Name:        "move_block",
		Description: "Move a block of a node to another node of the composition.",
	}, a.moveBlock)
	mcp.AddTool(a.server, &mcp.Tool{
		Name:        "rename",
		Description: "Rename a chunk, a module, or an item. Block headers, references, filters, items, and module .meta blocks follow, in the node and the nodes based on it.",
	}, a.rename)
	mcp.AddTool(a.server, &mcp.Tool{
		Name:        "operate_files",
		Description: "Operate files of a node with one shell command: rm [-r] [-f] PATH..., or mv SOURCE... TARGET.",
	}, a.operateFiles)
	mcp.AddTool(a.server, &mcp.Tool{
		Name:        "describe",
		Description: "Replace the description of a node, or of the composition when no node is given.",
	}, a.describe)
	mcp.AddTool(a.server, &mcp.Tool{
		Name:        "search_blocks",
		Description: "List the blocks of a node and its bases whose comment or text contains a string, as a blocks:// resource does.",
	}, a.searchBlocks)
	for _, r := range fixedResources {
		a.server.AddResource(&mcp.Resource{
			URI:         r.uri,
			Name:        r.name,
			Description: r.desc,
			MIMEType:    r.mime,
		}, a.handle)
	}
	for _, t := range resourceTemplates {
		a.server.AddResourceTemplate(&mcp.ResourceTemplate{
			URITemplate: t.uri,
			Name:        t.name,
			Description: t.desc,
			MIMEType:    t.mime,
		}, a.handle)
	}
	return a
}

func nullableStringSchema[T any](field string) *jsonschema.Schema {
	s, err := jsonschema.For[T](nil)
	if err != nil {
		panic(err)
	}
	prop := s.Properties[field]
	s.Properties[field] = &jsonschema.Schema{
		Description: prop.Description,
		AnyOf: []*jsonschema.Schema{
			{Type: "null"},
			{Type: "string"},
		},
	}
	return s
}

func toolErr(err error) (*mcp.CallToolResult, any, error) {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}},
	}, nil, nil
}

func toolText(text string) (*mcp.CallToolResult, any, error) {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}, map[string]any{"text": text}, nil
}

func evalReporting(composer, node string, chain []Block, maps []Mapping, ref ChunkRef, filters []Filter) (string, error) {
	return evalReportingInScope(composer, node, chain, maps, ref.module(), ref, filters)
}

func evalReportingInScope(composer, node string, chain []Block, maps []Mapping, scopeMod ModulePath, ref ChunkRef, filters []Filter) (string, error) {
	var stderr bytes.Buffer
	ev := NewEvaluator(chain, maps, &stderr)
	ev.setIdentity(composer, node)
	text, err := ev.EvalInScope(scopeMod, ref, filters)
	if err != nil {
		if msg := strings.TrimRight(stderr.String(), "\n"); msg != "" {
			return "", fmt.Errorf("%w\n%s", err, msg)
		}
		return "", err
	}
	return text, nil
}

func mimeOf(uri string) string {
	if !strings.HasPrefix(uri, "file:") {
		return "application/json"
	}
	return "text/plain"
}

func readOrigin(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errString("could not read '" + path + "'")
	}
	return data, nil
}

func emptySub() []treeJSON {
	return []treeJSON{}
}

func newNest() *nest {
	return &nest{leaves: map[string]bool{}, subs: map[string]*nest{}}
}

func describeModules(blocks []Block) (map[string]moduleMeta, error) {
	meta, _, _, err := extractModuleMeta(blocks)
	return meta, err
}

func modDescOf(meta map[string]moduleMeta, path []Name) string {
	if meta == nil {
		return ""
	}
	return meta[moduleKey(ModulePath(path))].Description
}

func chunkTree(blocks []Block, maps []Mapping) (treeJSON, error) {
	if _, err := describeModules(blocks); err != nil {
		return treeJSON{}, err
	}
	return chunkTreeFromAnalysis(analyzeNode(blocks, maps)), nil
}

func fileTree(blocks []Block, mappings []Mapping) (treeJSON, error) {
	if _, err := describeModules(blocks); err != nil {
		return treeJSON{}, err
	}
	return fileTreeWith(blocks, mappings), nil
}

func itemTree(blocks []Block, _ []Mapping) (treeJSON, error) {
	meta, err := describeModules(blocks)
	if err != nil {
		return treeJSON{}, err
	}
	return itemTreeWith(blocks, meta), nil
}

func labelTree(blocks []Block, _ []Mapping) (treeJSON, error) {
	return specializationTree(blocks, nil)
}

func nodeTree(w *World) treeJSON {
	children := map[string][]*Node{}
	ground := map[string]bool{}
	var root *Node
	for i := range w.Nodes {
		n := &w.Nodes[i]
		if i < w.localAt {
			ground[n.pathString()] = true
		}
		if len(n.Base) == 0 {
			root = n
			continue
		}
		children[formatNodePath(n.Base)] = append(children[formatNodePath(n.Base)], n)
	}
	if root == nil {
		return treeJSON{SubTrees: emptySub()}
	}
	var build func(*Node) treeJSON
	build = func(n *Node) treeJSON {
		path := n.pathString()
		t := treeJSON{
			Name:        n.Name,
			Description: n.Description,
			ReadOnly:    ground[path],
			SubTrees:    emptySub(),
			Leaf:        true,
		}
		for _, c := range children[path] {
			t.SubTrees = append(t.SubTrees, build(c))
		}
		return t
	}
	tree := build(root)
	assignRefs(&tree, "node", "node", true)
	return tree
}

func specializationTree(blocks []Block, only *ChunkRef) (treeJSON, error) {
	if _, err := describeModules(blocks); err != nil {
		return treeJSON{}, err
	}
	return specializationTreeWith(blocks, only), nil
}

func indexTree(t treeJSON, includeRoot bool) map[string]treePlace {
	out := map[string]treePlace{}
	var walk func(treeJSON, []string)
	walk = func(node treeJSON, path []string) {
		out[node.Ref] = treePlace{names: append([]string{}, path...), leaf: node.Leaf}
		for _, sub := range node.SubTrees {
			next := append(append([]string{}, path...), sub.Name)
			walk(sub, next)
		}
	}
	var start []string
	if includeRoot && t.Name != "" {
		start = []string{t.Name}
	}
	walk(t, start)
	return out
}

func chunkRefOf(p treePlace) ChunkRef {
	if len(p.names) == 0 {
		return ChunkRef{}
	}
	mod := make(ModulePath, len(p.names)-1)
	for i, name := range p.names[:len(p.names)-1] {
		mod[i] = Name(name)
	}
	return ChunkRef{Module: mod, Chunk: Name(p.names[len(p.names)-1])}
}

func selectBlockIndices(kind string, na *nodeAnalysis, refs []string) ([]int, error) {
	var got []int
	switch kind {
	case "module":
		mod, err := moduleByRef(na, refs[0])
		if err != nil {
			return nil, err
		}
		return na.moduleBlockIndices(mod, false), nil
	case "subtree":
		mod, err := moduleByRef(na, refs[0])
		if err != nil {
			return nil, err
		}
		return na.moduleBlockIndices(mod, true), nil
	case "refer":
		item, err := itemByRef(na.chain, refs[0])
		if err != nil {
			return nil, err
		}
		for i, b := range na.chain {
			if na.isOverridden(i) {
				continue
			}
			if carries(b.Items, item) {
				got = append(got, i)
			}
		}
		return got, nil
	case "specialization":
		labels, err := labelsByRefFromAnalysis(na, refs[0])
		if err != nil {
			return nil, err
		}
		return na.blocksByHeaderChainIndices(labels), nil
	case "define":
		item, err := itemByRef(na.chain, refs[0])
		if err != nil {
			return nil, err
		}
		for i, b := range na.chain {
			if na.isOverridden(i) {
				continue
			}
			if carries(b.Defines, item) {
				got = append(got, i)
			}
		}
		return got, nil
	}
	ref, err := chunkByRefFromAnalysis(na, refs[0])
	if err != nil {
		return nil, err
	}
	if ref.Labels, err = labelsByRefFromAnalysis(na, refs[1]); err != nil {
		return nil, err
	}
	switch kind {
	case "apply":
		return na.matchingBlockIndices(ref)
	case "effective":
		got, _, err := na.effectiveBlockIndices(ref)
		return got, err
	}
	return na.dependentBlockIndices(ref), nil
}

func selectBlocks(kind string, chain []Block, maps []Mapping, refs []string) ([]Block, error) {
	na := analyzeNode(chain, maps)
	idxs, err := selectBlockIndices(kind, na, refs)
	if err != nil {
		return nil, err
	}
	out := make([]Block, len(idxs))
	for i, idx := range idxs {
		out[i] = chain[idx]
	}
	return out, nil
}

func moduleStrings(mod ModulePath) []string {
	out := make([]string, len(mod))
	for i, n := range mod {
		out[i] = string(n)
	}
	return out
}

func moduleRefOf(mod ModulePath) string {
	return refOf("module", moduleStrings(mod)...)
}

func chunkRefOfBase(mod ModulePath, name Name) string {
	return refOf("chunk", append(moduleStrings(mod), string(name))...)
}

func mappingRef(mod ModulePath, relPath string) string {
	return refOf("mapping", append(moduleStrings(mod), relPath)...)
}

func itemRefOf(it Item) string {
	return refOf("item", append(moduleStrings(it.Module), string(it.Name))...)
}

func labelsRefOf(chain []Label) string {
	if len(chain) == 0 {
		return refOf("labels")
	}
	names := make([]string, len(chain))
	for i, l := range chain {
		names[len(chain)-1-i] = l.String()
	}
	return refOf("labels", names...)
}

func labelStrings(chain []Label) []string {
	if len(chain) == 0 {
		return nil
	}
	out := make([]string, len(chain))
	for i, l := range chain {
		out[i] = l.String()
	}
	return out
}

func formatLabelChain(chain []Label) string {
	if len(chain) == 0 {
		return ""
	}
	var b strings.Builder
	for i, label := range chain {
		if i > 0 {
			b.WriteString("@:")
		}
		if i == 0 {
			if len(label.Module) > 0 {
				b.WriteString(formatModule(label.Module))
				b.WriteString("@/")
			}
		} else if !modulesEqual(label.Module, chain[i-1].Module) {
			if len(label.Module) == 0 {
				b.WriteString("@/")
			} else {
				b.WriteString(formatModule(label.Module))
				b.WriteString("@/")
			}
		}
		b.WriteString(string(label.Name))
	}
	return b.String()
}

func blockListFromIndices(w *World, node *Node, na *nodeAnalysis, idxs []int) []blockJSON {
	ground := map[string]bool{}
	for i := 0; i < w.localAt && i < len(w.Nodes); i++ {
		ground[w.Nodes[i].pathString()] = true
	}
	ownerNode := make([]string, len(na.chain))
	ownerRO := make([]bool, len(na.chain))
	if rev, err := w.ancestry(node.pathString()); err == nil {
		pos := 0
		for k := len(rev) - 1; k >= 0; k-- {
			n := rev[k]
			nRef := ""
			if n != node {
				nRef = nodeRef(*n)
			}
			ro := ground[n.pathString()]
			for range n.Own {
				if pos < len(na.chain) {
					ownerNode[pos] = nRef
					ownerRO[pos] = ro
				}
				pos++
			}
		}
	}
	catalogSet := catalogBaseSet(na)
	itemDescs := itemDescMap(na)
	usedByCache := map[string]int{}
	out := make([]blockJSON, len(idxs))
	for i, idx := range idxs {
		b := na.chain[idx]
		var rb resolvedBlock
		if idx >= 0 && idx < len(na.blocks) {
			rb = na.blocks[idx]
		}
		hChain := na.headerChain(idx)
		hdr := &blockHeaderJSON{
			Chunk:  chunkRefOfBase(b.Ref.Module, b.Ref.Chunk),
			Spec:   labelsRefOf(hChain),
			Labels: labelStrings(hChain),
			Full:   formatCanonicalChunk(hChain, b.Ref.base()),
			IsFile: b.IsFile,
		}
		if b.isMeta() {
			hdr.Chunk = ""
		} else if !b.IsFile {
			ck := canonicalChunkKey(hChain, b.Ref.base())
			cnt, ok := usedByCache[ck]
			if !ok {
				cnt = len(na.dependentBlockIndices(ChunkRef{Labels: hChain, Module: b.Ref.Module, Chunk: b.Ref.Chunk}))
				usedByCache[ck] = cnt
			}
			hdr.UsedBy = cnt
		}
		s := na.scopeFor(b.Module())
		resolveUse := func(raw ChunkRef, pre resolvedChunk, isFilter, declare, noProp bool) blockRefJSON {
			rc := pre
			if rc.base.Chunk == "" {
				if ch, base, ok := s.resolveRef(raw); ok {
					rc = resolvedChunk{chain: ch, base: base}
				} else {
					rc = resolvedChunk{chain: raw.Labels, base: raw.base()}
				}
			}
			cRef := ""
			if catalogSet[rc.base.key()] {
				cRef = chunkRefOfBase(rc.base.Module, rc.base.Chunk)
			}
			return blockRefJSON{
				Chunk:       cRef,
				Spec:        labelsRefOf(rc.chain),
				Labels:      labelStrings(rc.chain),
				Full:        rc.String(),
				IsFile:      na.isFileBase(rc.base),
				IsFilter:    isFilter,
				Declare:     declare,
				NoPropagate: noProp,
			}
		}
		var refs []blockRefJSON
		for pi, pt := range b.Parts {
			if pt.Ref == nil {
				continue
			}
			if pt.Ref.Chunk != "" {
				refs = append(refs, resolveUse(pt.Ref.ChunkRef, rb.partRef(pi), false, pt.Ref.Declare, pt.Ref.NoPropagate))
			}
			pf := rb.partFiltersAt(pi)
			for fi, f := range pt.Ref.Filters {
				var pre resolvedChunk
				if fi < len(pf) {
					pre = pf[fi]
				}
				refs = append(refs, resolveUse(f.Ref, pre, true, false, false))
			}
		}
		for fi, f := range b.Filters {
			var pre resolvedChunk
			if fi < len(rb.blkFilters) {
				pre = rb.blkFilters[fi]
			}
			refs = append(refs, resolveUse(f.Ref, pre, true, false, false))
		}
		var items []blockItemJSON
		if len(b.Items) > 0 {
			items = make([]blockItemJSON, len(b.Items))
			for j, it := range b.Items {
				items[j] = blockItemJSON{
					Name:        string(it.Name),
					Module:      formatModule(it.Module),
					Full:        formatItem(it),
					Ref:         itemRefOf(it),
					Defines:     carries(b.Defines, it),
					Description: itemDescs[it.key()],
				}
			}
		}
		out[i] = blockJSON{
			Ref:      blockRef(b),
			Node:     ownerNode[idx],
			ReadOnly: ownerRO[idx],
			Module:   formatModule(b.Module()),
			Exported: b.Exported,
			Header:   hdr,
			Refs:     refs,
			Items:    items,
			Comment:  strings.TrimSpace(b.Comment),
			Text:     strings.TrimRight(b.Raw, " \t\r\n"),
		}
	}
	return out
}

func blockList(w *World, node *Node, blocks []Block) []blockJSON {
	owner := map[string]string{}
	rev, _ := w.ancestry(node.pathString())
	for _, n := range rev[min(1, len(rev)):] {
		for _, b := range n.Own {
			owner[fmt.Sprintf("%s:%d", b.Source, b.StartLine)] = nodeRef(*n)
		}
	}
	out := make([]blockJSON, len(blocks))
	for i, b := range blocks {
		out[i] = blockJSON{
			Ref:     blockRef(b),
			Node:    owner[fmt.Sprintf("%s:%d", b.Source, b.StartLine)],
			Comment: strings.TrimSpace(b.Comment),
			Text:    strings.TrimRight(b.Raw, " \t\r\n"),
		}
	}
	return out
}

func inputSchema[T any]() *jsonschema.Schema {
	s, err := jsonschema.For[T](nil)
	if err != nil {
		panic(err)
	}
	return s
}

func plainArrays(s *jsonschema.Schema) *jsonschema.Schema {
	if len(s.Types) > 0 && slices.Contains(s.Types, "array") {
		s.Types, s.Type = nil, "array"
	}
	for _, prop := range s.Properties {
		plainArrays(prop)
	}
	if s.Items != nil {
		plainArrays(s.Items)
	}
	return s
}

func refOf(kind string, names ...string) string {
	h := sha256.New()
	h.Write([]byte(kind))
	for _, name := range names {
		h.Write([]byte{0})
		h.Write([]byte(name))
	}
	return hex.EncodeToString(h.Sum(nil))[:10]
}

func blockRef(b Block) string {
	return refOf("block", strings.TrimRight(b.Raw, " \t\r\n"))
}

func compositionRef(w *World) string {
	return refOf("composition", w.Dir)
}

func nodeRef(n Node) string {
	return refOf("node", n.path()...)
}

func assignRefs(t *treeJSON, branch, leaf string, includeRoot bool) {
	var walk func(*treeJSON, []string)
	walk = func(node *treeJSON, path []string) {
		kind := branch
		if node.Leaf {
			kind = leaf
		}
		node.Ref = refOf(kind, path...)
		for i := range node.SubTrees {
			sub := &node.SubTrees[i]
			walk(sub, append(append([]string{}, path...), sub.Name))
		}
	}
	var start []string
	if includeRoot && t.Name != "" {
		start = []string{t.Name}
	}
	walk(t, start)
}

func nodeByRef(w *World, ref string) (*Node, error) {
	for i := range w.Nodes {
		if nodeRef(w.Nodes[i]) == ref {
			return &w.Nodes[i], nil
		}
	}
	return nil, fmt.Errorf("unknown node '%s'", ref)
}

func chunkByRefFromAnalysis(na *nodeAnalysis, ref string) (ChunkRef, error) {
	tree := chunkCatalog(na)
	place, ok := indexTree(tree, false)[ref]
	if !ok || !place.leaf {
		return ChunkRef{}, fmt.Errorf("unknown chunk '%s'", ref)
	}
	return chunkRefOf(place), nil
}

func chunkByRef(blocks []Block, maps []Mapping, ref string) (ChunkRef, error) {
	return chunkByRefFromAnalysis(analyzeNode(blocks, maps), ref)
}

func moduleByRef(na *nodeAnalysis, ref string) (ModulePath, error) {
	tree := chunkCatalog(na)
	place, ok := indexTree(tree, false)[ref]
	if !ok || place.leaf {
		return nil, fmt.Errorf("unknown module '%s'", ref)
	}
	if len(place.names) == 0 {
		return nil, nil
	}
	return ModulePath(toNames(place.names)), nil
}

func fileEntryByRef(blocks []Block, maps []Mapping, ref string) (scopeFile, error) {
	na := analyzeNode(blocks, maps)
	ix := na.collectFiles()
	tree := fileTreeFromIndex(ix)
	if place, ok := indexTree(tree, false)[ref]; ok && place.leaf {
		return ix.lookup(strings.Join(place.names, "/"))
	}
	for i, b := range na.chain {
		if na.isOverridden(i) || !b.IsFile {
			continue
		}
		if chunkRefOfBase(b.Ref.Module, b.Path) == ref {
			return scopeFile{
				module:     b.Ref.Module,
				path:       string(b.Path),
				executable: b.Executable,
				archive:    true,
				blockIdx:   i,
			}, nil
		}
	}
	for _, m := range na.mappings {
		if mappingRef(m.Module, m.RelPath) == ref {
			isDir := m.TrailingSlash
			if !isDir && m.Origin != "" {
				if st, err := os.Stat(m.Origin); err == nil && st.IsDir() {
					isDir = true
				}
			}
			return scopeFile{
				module:   m.Module,
				path:     m.RelPath,
				mapping:  true,
				dir:      isDir,
				origin:   m.Origin,
				readOnly: m.ReadOnly,
			}, nil
		}
	}
	return scopeFile{}, fmt.Errorf("unknown file '%s'", ref)
}

func itemByRef(blocks []Block, ref string) (Item, error) {
	tree := itemTreeWith(blocks, nil)
	place, ok := indexTree(tree, false)[ref]
	if !ok || !place.leaf || len(place.names) == 0 {
		return Item{}, fmt.Errorf("unknown item '%s'", ref)
	}
	return Item{
		Module: ModulePath(toNames(place.names[:len(place.names)-1])),
		Name:   Name(place.names[len(place.names)-1]),
	}, nil
}

func toNames(names []string) []Name {
	out := make([]Name, len(names))
	for i, name := range names {
		out[i] = Name(name)
	}
	return out
}

func parseLabelString(s string) Label {
	it, err := ParseItem(s)
	if err != nil {
		return Label{Name: Name(s)}
	}
	return Label{Module: it.Module, ExplicitMod: it.ExplicitMod, Name: it.Name}
}

func labelsByRefFromAnalysis(na *nodeAnalysis, ref string) ([]Label, error) {
	tree := specializationTreeFromAnalysis(na, nil)
	place, ok := indexTree(tree, false)[ref]
	if !ok {
		return nil, fmt.Errorf("unknown specialization '%s'", ref)
	}
	labels := make([]Label, len(place.names))
	for i, name := range place.names {
		labels[len(place.names)-1-i] = parseLabelString(name)
	}
	return labels, nil
}

func labelsByRef(blocks []Block, ref string) ([]Label, error) {
	return labelsByRefFromAnalysis(analyzeNode(blocks, nil), ref)
}

func catalogBaseSet(na *nodeAnalysis) map[string]bool {
	out := map[string]bool{}
	for i, b := range na.chain {
		if na.isOverridden(i) || b.isMeta() {
			continue
		}
		out[b.Ref.base().key()] = true
		for _, pt := range b.Parts {
			if pt.Ref != nil && pt.Ref.Declare && pt.Ref.Chunk != "" && len(pt.Ref.Labels) == 0 {
				db := pt.Ref.base()
				if !na.isFileBase(db) {
					out[db.key()] = true
				}
			}
		}
	}
	return out
}

func buildChunkTree(na *nodeAnalysis, includeUnexported bool) treeJSON {
	return buildChunkTreeWithGround(na, includeUnexported, 0)
}

func chunkCatalog(na *nodeAnalysis) treeJSON {
	return buildChunkTree(na, true)
}

func chunkTreeFromAnalysis(na *nodeAnalysis) treeJSON {
	return buildChunkTree(na, false)
}

func buildScopeJSON(w *World, node *Node, na *nodeAnalysis, mod ModulePath) scopeJSON {
	s := na.scopeFor(mod)
	expMap := na.chunkExportedMap()
	groundBlocks := groundBlockCount(w, node)
	modFromGround, modReadOnly, _, _ := moduleGroundInfo(na, groundBlocks)
	itemDescs := itemDescMap(na)

	mapOwner := map[string]string{}
	if w != nil && node != nil {
		if rev, err := w.ancestry(node.pathString()); err == nil {
			for k := len(rev) - 1; k >= 0; k-- {
				n := rev[k]
				nRef := ""
				if n != node {
					nRef = nodeRef(*n)
				}
				for _, m := range n.Mappings {
					mapOwner[mappingKey(m.Module, m.RelPath)] = nRef
				}
			}
		}
	}

	subItemCount := map[string]int{}
	seenDefItem := map[string]bool{}
	itemHasLocalDef := map[string]bool{}
	for i, b := range na.chain {
		if na.isOverridden(i) {
			continue
		}
		isLocal := i >= groundBlocks
		for _, def := range b.Defines {
			dk := def.key()
			if isLocal {
				itemHasLocalDef[dk] = true
			}
			if seenDefItem[dk] {
				continue
			}
			seenDefItem[dk] = true
			for k := 1; k <= len(def.Module); k++ {
				subItemCount[moduleKey(def.Module[:k])]++
			}
		}
	}

	subSeen := map[Name]bool{}
	addModPrefix := func(m ModulePath) {
		if len(m) > len(mod) && modulesEqual(m[:len(mod)], mod) {
			subSeen[m[len(mod)]] = true
		}
	}
	for i, b := range na.chain {
		if na.isOverridden(i) {
			continue
		}
		addModPrefix(b.Module())
		addModPrefix(b.Ref.Module)
	}
	for _, m := range na.mappings {
		addModPrefix(m.Module)
	}
	subNames := make([]Name, 0, len(subSeen))
	for name := range subSeen {
		subNames = append(subNames, name)
	}
	slices.Sort(subNames)
	submodules := make([]scopeModuleJSON, len(subNames))
	for i, name := range subNames {
		subPath := append(copyModule(mod), name)
		mk := moduleKey(subPath)
		submodules[i] = scopeModuleJSON{
			Name:        string(name),
			Path:        formatModule(subPath),
			Ref:         moduleRefOf(subPath),
			Description: na.meta[mk].Description,
			Exported:    na.modExp[mk],
			FromGround:  modFromGround[mk],
			ReadOnly:    modReadOnly[mk],
			BlockCount:  len(na.moduleBlockIndices(subPath, true)),
			ItemCount:   subItemCount[mk],
		}
	}

	mappings := []scopeMappingJSON{}
	for _, m := range na.mappings {
		if !modulesEqual(m.Module, mod) {
			continue
		}
		isDir := m.TrailingSlash
		if !isDir && m.Origin != "" {
			if st, err := os.Stat(m.Origin); err == nil && st.IsDir() {
				isDir = true
			}
		}
		mappings = append(mappings, scopeMappingJSON{
			Path:     m.RelPath,
			PathSpec: m.PathSpec,
			Origin:   m.OriginSpec,
			Node:     mapOwner[mappingKey(m.Module, m.RelPath)],
			Dir:      isDir,
			Exported: m.Exported,
			ReadOnly: m.ReadOnly,
			Ref:      mappingRef(m.Module, m.RelPath),
		})
	}
	slices.SortFunc(mappings, func(a, b scopeMappingJSON) int {
		return cmp.Compare(a.Path, b.Path)
	})

	ownChunkMap := map[string]BaseChunk{}
	ownChunkKind := map[string]string{}
	for i, b := range na.chain {
		if na.isOverridden(i) || b.isMeta() {
			continue
		}
		if b.IsFile {
			if modulesEqual(b.Ref.Module, mod) {
				bc := b.Ref.base()
				ownChunkMap[bc.key()] = bc
				ownChunkKind[bc.key()] = "file"
			}
			continue
		}
		if len(b.Ref.Labels) == 0 && modulesEqual(b.Ref.Module, mod) {
			bc := b.Ref.base()
			ownChunkMap[bc.key()] = bc
			if ownChunkKind[bc.key()] == "" {
				ownChunkKind[bc.key()] = "chunk"
			}
		}
		for _, pt := range b.Parts {
			if pt.Ref != nil && pt.Ref.Declare && pt.Ref.Chunk != "" && len(pt.Ref.Labels) == 0 && modulesEqual(pt.Ref.Module, mod) {
				bc := pt.Ref.base()
				if !na.isFileBase(bc) {
					ownChunkMap[bc.key()] = bc
					if ownChunkKind[bc.key()] == "" {
						ownChunkKind[bc.key()] = "chunk"
					}
				}
			}
		}
	}
	ownBCs := make([]BaseChunk, 0, len(ownChunkMap))
	for _, bc := range ownChunkMap {
		ownBCs = append(ownBCs, bc)
	}
	slices.SortFunc(ownBCs, compareBaseChunks)
	ownChunks := make([]scopeChunkJSON, len(ownBCs))
	for i, bc := range ownBCs {
		k := ownChunkKind[bc.key()]
		if k == "" {
			k = "chunk"
		}
		ownChunks[i] = scopeChunkJSON{
			Name:     string(bc.Chunk),
			Module:   formatModule(bc.Module),
			Full:     bc.String(),
			Ref:      chunkRefOfBase(bc.Module, bc.Chunk),
			Kind:     k,
			Exported: expMap[bc.key()],
		}
	}
	seenSpecs := map[string]bool{}
	var ownSpecs []specEntryJSON
	for _, ch := range na.specializationChains(nil) {
		if len(ch) == 0 || !modulesEqual(ch[0].Module, mod) {
			continue
		}
		r := labelsRefOf(ch)
		if seenSpecs[r] {
			continue
		}
		seenSpecs[r] = true
		ownSpecs = append(ownSpecs, specEntryJSON{
			Labels: labelStrings(ch),
			Text:   formatLabelChain(ch),
			Ref:    r,
		})
	}
	slices.SortFunc(ownSpecs, func(a, b specEntryJSON) int {
		if c := cmp.Compare(len(a.Labels), len(b.Labels)); c != 0 {
			return c
		}
		return cmp.Compare(a.Text, b.Text)
	})
	groundLabels := map[string]bool{}
	localDirectSpecs := map[string]bool{}
	if groundBlocks > 0 {
		for i := 0; i < groundBlocks && i < len(na.chain); i++ {
			if na.isOverridden(i) || na.chain[i].isMeta() {
				continue
			}
			b := na.chain[i]
			for _, l := range na.headerChain(i) {
				groundLabels[l.key()] = true
			}
			gs := na.scopeFor(b.Module())
			b.forEachUse(func(u ChunkRef, _, _, _ bool) {
				for _, l := range gs.resolveUseOrRaw(u) {
					groundLabels[l.key()] = true
				}
			})
		}
		for _, idx := range s.blockIdxs {
			if idx < groundBlocks || na.chain[idx].isMeta() {
				continue
			}
			b := na.chain[idx]
			if h := na.headerChain(idx); len(h) > 0 {
				localDirectSpecs[labelsRefOf(h)] = true
			}
			if isModuleAncestorOrSelf(b.Module(), mod) {
				bs := na.scopeFor(b.Module())
				b.forEachUse(func(u ChunkRef, _, _, _ bool) {
					if uch := bs.resolveUseOrRaw(u); len(uch) > 0 {
						localDirectSpecs[labelsRefOf(uch)] = true
					}
				})
			}
		}
	}
	isGroundSpec := func(sub []Label, ref string) bool {
		if groundBlocks <= 0 || localDirectSpecs[ref] {
			return false
		}
		for _, l := range sub {
			if !groundLabels[l.key()] {
				return false
			}
		}
		return true
	}
	seenVisSpecs := map[string]bool{}
	visibleSpecs := []specEntryJSON{}
	for _, ch := range na.specializationChainsInScope(mod, nil) {
		for j := 0; j < len(ch); j++ {
			sub := ch[j:]
			r := labelsRefOf(sub)
			if seenVisSpecs[r] {
				continue
			}
			seenVisSpecs[r] = true
			visibleSpecs = append(visibleSpecs, specEntryJSON{
				Labels:     labelStrings(sub),
				Text:       formatLabelChain(sub),
				Ref:        r,
				FromGround: isGroundSpec(sub, r),
			})
		}
	}
	slices.SortFunc(visibleSpecs, func(a, b specEntryJSON) int {
		if c := cmp.Compare(len(a.Labels), len(b.Labels)); c != 0 {
			return c
		}
		return cmp.Compare(a.Text, b.Text)
	})

	sfiles := append([]scopeFile(nil), s.files...)
	slices.SortFunc(sfiles, func(a, b scopeFile) int {
		return cmp.Compare(a.path, b.path)
	})
	visibleFiles := make([]scopeFileJSON, len(sfiles))
	for i, sf := range sfiles {
		kind := "archive"
		ref := chunkRefOfBase(sf.module, Name(sf.path))
		if sf.isMapping() {
			kind = "mapping"
			ref = mappingRef(sf.module, sf.path)
		}
		fromGround := sf.readOnly || (!sf.isMapping() && sf.blockIdx < groundBlocks)
		visibleFiles[i] = scopeFileJSON{
			Path:       sf.path,
			Module:     formatModule(sf.module),
			Kind:       kind,
			Dir:        sf.isDir(),
			Executable: sf.executable && sf.archive,
			FromGround: fromGround,
			ReadOnly:   sf.readOnly || fromGround,
			Ref:        ref,
		}
	}

	bcs := make([]BaseChunk, 0, len(s.baseChunks))
	for _, bc := range s.baseChunks {
		bcs = append(bcs, bc)
	}
	slices.SortFunc(bcs, compareBaseChunks)
	visibleChunks := make([]scopeChunkJSON, len(bcs))
	for i, bc := range bcs {
		visibleChunks[i] = scopeChunkJSON{
			Name:     string(bc.Chunk),
			Module:   formatModule(bc.Module),
			Full:     bc.String(),
			Ref:      chunkRefOfBase(bc.Module, bc.Chunk),
			Exported: expMap[bc.key()],
		}
	}

	its := make([]Item, 0, len(s.definedItems))
	var ownIts []Item
	for _, it := range s.definedItems {
		its = append(its, it)
		if modulesEqual(it.Module, mod) {
			ownIts = append(ownIts, it)
		}
	}
	slices.SortFunc(its, compareItems)
	visibleItems := make([]scopeItemJSON, len(its))
	for i, it := range its {
		visibleItems[i] = scopeItemJSON{
			Name:        string(it.Name),
			Module:      formatModule(it.Module),
			Full:        formatItem(it),
			Ref:         itemRefOf(it),
			Description: itemDescs[it.key()],
			FromGround:  groundBlocks > 0 && !itemHasLocalDef[it.key()],
		}
	}
	slices.SortFunc(ownIts, func(a, b Item) int {
		if c := cmp.Compare(itemKindRank(a.Name), itemKindRank(b.Name)); c != 0 {
			return c
		}
		return compareItems(a, b)
	})
	definedItems := make([]scopeItemJSON, len(ownIts))
	for i, it := range ownIts {
		definedItems[i] = scopeItemJSON{
			Name:        string(it.Name),
			Module:      formatModule(it.Module),
			Full:        formatItem(it),
			Ref:         itemRefOf(it),
			Description: itemDescs[it.key()],
			FromGround:  groundBlocks > 0 && !itemHasLocalDef[it.key()],
		}
	}

	mk := moduleKey(mod)
	return scopeJSON{
		Module:            formatModule(mod),
		Ref:               moduleRefOf(mod),
		Description:       na.meta[mk].Description,
		Exported:          na.modExp[mk],
		BlockCount:        len(na.moduleBlockIndices(mod, false)),
		SubtreeBlockCount: len(na.moduleBlockIndices(mod, true)),
		Submodules:        submodules,
		Mappings:          mappings,
		OwnChunks:         ownChunks,
		OwnSpecs:          ownSpecs,
		DefinedItems:      definedItems,
		VisibleFiles:      visibleFiles,
		VisibleChunks:     visibleChunks,
		VisibleItems:      visibleItems,
		VisibleSpecs:      visibleSpecs,
	}
}

func buildChunkInfoJSON(na *nodeAnalysis, ref ChunkRef) chunkInfoJSON {
	base := ref.base()
	isFile := na.isFileBase(base)
	kind := "chunk"
	if isFile {
		kind = "file"
	}
	expMap := na.chunkExportedMap()
	rootRef := labelsRefOf(nil)
	specs := []specEntryJSON{{
		Labels: []string{},
		Text:   "",
		Ref:    rootRef,
	}}
	if !isFile {
		seen := map[string]bool{rootRef: true}
		var extras []specEntryJSON
		for _, ch := range na.specializationChains(&ref) {
			if len(ch) == 0 {
				continue
			}
			r := labelsRefOf(ch)
			if seen[r] {
				continue
			}
			seen[r] = true
			extras = append(extras, specEntryJSON{
				Labels: labelStrings(ch),
				Text:   formatLabelChain(ch),
				Ref:    r,
			})
		}
		slices.SortFunc(extras, func(a, b specEntryJSON) int {
			if c := cmp.Compare(len(a.Labels), len(b.Labels)); c != 0 {
				return c
			}
			return cmp.Compare(a.Text, b.Text)
		})
		specs = append(specs, extras...)
	}
	return chunkInfoJSON{
		Name:            string(base.Chunk),
		Module:          formatModule(base.Module),
		Full:            base.String(),
		Ref:             chunkRefOfBase(base.Module, base.Chunk),
		Kind:            kind,
		Exported:        expMap[base.key()],
		Specializations: specs,
	}
}

func chunkTreeWith(blocks []Block, meta map[string]moduleMeta) treeJSON {
	return chunkTreeFromAnalysis(analyzeNode(blocks, nil))
}

func fileTreeFromIndex(ix nodeFileIndex) treeJSON {
	root := newNest()
	for _, sf := range ix.entries() {
		parts := strings.Split(sf.filePath(), "/")
		cur := root
		for _, part := range parts[:len(parts)-1] {
			cur = cur.addSub(part)
		}
		last := parts[len(parts)-1]
		if !sf.isDir() {
			cur.addLeaf(last)
			continue
		}
		cur.addSub(last)
	}
	tree := root.treeWith("/", "", nil, nil, nil)
	assignRefs(&tree, "directory", "file", false)
	return tree
}

func fileTreeWith(blocks []Block, mappings []Mapping) treeJSON {
	return fileTreeFromIndex(analyzeNode(blocks, mappings).collectFiles())
}

func itemTreeWith(blocks []Block, meta map[string]moduleMeta) treeJSON {
	na := analyzeNode(blocks, nil)
	itemDescs := itemDescMap(na)
	root := newNest()
	for _, b := range blocks {
		for _, it := range b.Items {
			cur := root
			for _, modName := range it.Module {
				cur = cur.addSub(string(modName))
			}
			cur.addLeaf(string(it.Name))
		}
	}
	tree := root.treeWith("/", modDescOf(meta, nil), nil,
		func(path []Name) string { return modDescOf(meta, path) },
		func(path []Name, name string) string {
			return itemDescs[Item{Module: ModulePath(path), Name: Name(name)}.key()]
		},
	)
	assignRefs(&tree, "domain", "item", false)
	return tree
}

func specializationTreeFromAnalysis(na *nodeAnalysis, only *ChunkRef) treeJSON {
	type specNode struct {
		name  string
		path  []string
		kids  []*specNode
		index map[string]*specNode
	}
	root := &specNode{name: "/", index: map[string]*specNode{}}
	ensure := func(labels []Label) {
		cur := root
		for i := len(labels) - 1; i >= 0; i-- {
			name := labels[i].String()
			child := cur.index[name]
			if child == nil {
				path := append(append([]string{}, cur.path...), name)
				child = &specNode{name: name, path: path, index: map[string]*specNode{}}
				cur.index[name] = child
				cur.kids = append(cur.kids, child)
			}
			cur = child
		}
	}

	for _, chain := range na.specializationChains(only) {
		ensure(chain)
	}

	var build func(*specNode) treeJSON
	build = func(n *specNode) treeJSON {
		t := treeJSON{
			Name:     n.name,
			SubTrees: emptySub(),
			Leaf:     true,
		}
		for _, c := range n.kids {
			t.SubTrees = append(t.SubTrees, build(c))
		}
		return t
	}
	tree := build(root)
	assignRefs(&tree, "labels", "labels", false)
	return tree
}

func specializationTreeWith(blocks []Block, only *ChunkRef) treeJSON {
	return specializationTreeFromAnalysis(analyzeNode(blocks, nil), only)
}

func groundBlockCount(w *World, node *Node) int {
	if w == nil || node == nil || w.localAt <= 0 {
		return 0
	}
	ground := map[string]bool{}
	for i := 0; i < w.localAt && i < len(w.Nodes); i++ {
		ground[w.Nodes[i].pathString()] = true
	}
	rev, err := w.ancestry(node.pathString())
	if err != nil {
		return 0
	}
	total := 0
	for k := len(rev) - 1; k >= 0; k-- {
		if ground[rev[k].pathString()] {
			total += len(rev[k].Own)
		}
	}
	return total
}

func firstParagraph(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if len(lines) > 0 {
				break
			}
			continue
		}
		lines = append(lines, trimmed)
	}
	return strings.Join(lines, " ")
}

func itemDescMap(na *nodeAnalysis) map[string]string {
	out := map[string]string{}
	for i, b := range na.chain {
		if na.isOverridden(i) || len(b.Defines) == 0 {
			continue
		}
		desc := firstParagraph(b.Comment)
		if desc == "" {
			continue
		}
		for _, it := range b.Defines {
			k := it.key()
			if out[k] == "" {
				out[k] = desc
			}
		}
	}
	return out
}

func moduleGroundInfo(na *nodeAnalysis, groundBlocks int) (modFromGround, modReadOnly, leafFromGround, leafReadOnly map[string]bool) {
	modFromGround = map[string]bool{}
	modReadOnly = map[string]bool{}
	leafFromGround = map[string]bool{}
	leafReadOnly = map[string]bool{}
	if groundBlocks <= 0 {
		return
	}
	modHasGround := map[string]bool{}
	modHasLocal := map[string]bool{}
	modHasLocalBase := map[string]bool{}
	metaFromGround := map[string]bool{}
	metaFromLocal := map[string]bool{}
	leafHasGround := map[string]bool{}
	leafHasLocal := map[string]bool{}
	markModPrefixes := func(m ModulePath, isGround bool) {
		for k := 1; k <= len(m); k++ {
			mk := moduleKey(m[:k])
			if isGround {
				modHasGround[mk] = true
			} else {
				modHasLocal[mk] = true
			}
		}
	}
	for i, b := range na.chain {
		if na.isOverridden(i) {
			continue
		}
		isG := i < groundBlocks
		if b.isMeta() {
			mk := moduleKey(b.Ref.Module)
			if isG {
				metaFromGround[mk] = true
			} else {
				metaFromLocal[mk] = true
			}
			markModPrefixes(b.Ref.Module, isG)
			continue
		}
		markModPrefixes(b.Module(), isG)
		bk := b.Ref.base().key()
		if isG {
			markModPrefixes(b.Ref.Module, true)
			leafHasGround[bk] = true
		} else if len(b.Ref.Labels) == 0 || modulesEqual(b.Module(), b.Ref.Module) {
			leafHasLocal[bk] = true
			if len(b.Ref.Labels) == 0 {
				for k := 1; k <= len(b.Ref.Module); k++ {
					modHasLocalBase[moduleKey(b.Ref.Module[:k])] = true
				}
			}
		}
		for _, pt := range b.Parts {
			if pt.Ref != nil && pt.Ref.Declare && pt.Ref.Chunk != "" && len(pt.Ref.Labels) == 0 {
				dk := pt.Ref.base().key()
				if isG {
					leafHasGround[dk] = true
				} else {
					leafHasLocal[dk] = true
				}
			}
		}
	}
	for _, m := range na.mappings {
		markModPrefixes(m.Module, m.ReadOnly)
	}
	for mk := range modHasGround {
		if !modHasLocal[mk] {
			modReadOnly[mk] = true
		}
		if metaFromGround[mk] || (!metaFromLocal[mk] && !modHasLocalBase[mk]) {
			modFromGround[mk] = true
		}
	}
	for bk := range leafHasGround {
		leafFromGround[bk] = true
		if !leafHasLocal[bk] {
			leafReadOnly[bk] = true
		}
	}
	return
}

func itemKindRank(name Name) int {
	s := string(name)
	switch {
	case strings.HasPrefix(s, "concept-"):
		return 0
	case strings.HasPrefix(s, "topic-"):
		return 1
	case strings.HasPrefix(s, "option-"), strings.HasPrefix(s, "term-"):
		return 2
	default:
		return 3
	}
}

func buildChunkTreeWithGround(na *nodeAnalysis, includeUnexported bool, groundBlocks int) treeJSON {
	root := newNest()
	expMap := na.chunkExportedMap()
	modFromGround, modReadOnly, leafFromGround, leafReadOnly := moduleGroundInfo(na, groundBlocks)
	leafKind := map[string]string{}
	addMod := func(mod ModulePath) *nest {
		cur := root
		for _, part := range mod {
			cur = cur.addSub(string(part))
		}
		return cur
	}
	addLeaf := func(base BaseChunk, kind string) {
		if base.Chunk == "" || base.Chunk == ".meta" {
			return
		}
		bk := base.key()
		if !includeUnexported && !expMap[bk] {
			return
		}
		cur := addMod(base.Module)
		cur.addLeaf(string(base.Chunk))
		if kind == "file" || leafKind[bk] == "" {
			leafKind[bk] = kind
		}
	}
	for i, b := range na.chain {
		if na.isOverridden(i) {
			continue
		}
		addMod(b.Module())
		addMod(b.Ref.Module)
		if b.isMeta() {
			continue
		}
		if b.IsFile {
			addLeaf(b.Ref.base(), "file")
		} else {
			addLeaf(b.Ref.base(), "chunk")
		}
		for _, pt := range b.Parts {
			if pt.Ref != nil && pt.Ref.Declare && pt.Ref.Chunk != "" && len(pt.Ref.Labels) == 0 {
				db := pt.Ref.base()
				if !na.isFileBase(db) {
					addLeaf(db, "chunk")
				}
			}
		}
	}
	for _, m := range na.mappings {
		addMod(m.Module)
	}

	var build func(n *nest, name string, path ModulePath) treeJSON
	build = func(n *nest, name string, path ModulePath) treeJSON {
		mk := moduleKey(path)
		t := treeJSON{
			Name:        name,
			Description: modDescOf(na.meta, path),
			Kind:        "module",
			Exported:    na.modExp[mk],
			FromGround:  len(path) > 0 && modFromGround[mk],
			ReadOnly:    len(path) > 0 && modReadOnly[mk],
			SubTrees:    emptySub(),
		}
		for _, e := range n.order {
			if e.module {
				sub := append(copyModule(path), Name(e.name))
				t.SubTrees = append(t.SubTrees, build(n.subs[e.name], e.name, sub))
			} else {
				bc := BaseChunk{Module: path, Chunk: Name(e.name)}
				bk := bc.key()
				k := leafKind[bk]
				if k == "" {
					k = "chunk"
				}
				t.SubTrees = append(t.SubTrees, treeJSON{
					Name:       e.name,
					Kind:       k,
					Exported:   expMap[bk],
					FromGround: leafFromGround[bk],
					ReadOnly:   leafReadOnly[bk],
					SubTrees:   emptySub(),
					Leaf:       true,
				})
			}
		}
		return t
	}
	tree := build(root, "/", nil)
	assignRefs(&tree, "module", "chunk", false)
	return tree
}
