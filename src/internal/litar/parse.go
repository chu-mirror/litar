package litar

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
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

type ParseError struct {
	Msg  string
	File string
	Line int
	Expr bool
}

type parser struct {
	src    []byte
	i      int
	file   string
	expr   bool
	lineAt int
	lineNo int
}

type qOpt struct {
	dotOK          bool
	allowEOF       bool
	inBodyOrFilter bool
	fileName       bool
	blockMod       ModulePath
}

type body struct {
	parts    []Part
	filters  []Filter
	items    []Item
	defines  []Item
	endsLine bool
	exported bool
}

type moduleMeta struct {
	Description string `json:"description"`
	Exported    bool   `json:"exported"`
}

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

func (e *ParseError) Error() string {
	if e.Expr {
		return e.Msg + " in expression"
	}
	if e.File != "" {
		return fmt.Sprintf("%s at line %d in '%s'", e.Msg, e.Line, e.File)
	}
	return e.Msg
}

func (p *parser) line() int {
	end := min(p.i, len(p.src))
	if p.lineNo == 0 || end < p.lineAt {
		p.lineAt, p.lineNo = 0, 1
	}
	p.lineNo += bytes.Count(p.src[p.lineAt:end], []byte{'\n'})
	p.lineAt = end
	return p.lineNo
}

func (p *parser) fail(msg string) error {
	if p.expr {
		return &ParseError{Msg: msg, Expr: true}
	}
	return &ParseError{Msg: msg, File: p.file, Line: p.line()}
}

func (p *parser) failAt(line int, msg string) error {
	if p.expr {
		return &ParseError{Msg: msg, Expr: true}
	}
	return &ParseError{Msg: msg, File: p.file, Line: line}
}

func (p *parser) atControl() (kind byte, n int, ok bool) {
	if p.i >= len(p.src) || p.src[p.i] != '@' {
		return 0, 0, false
	}
	if p.i+1 >= len(p.src) {
		return 0, 1, true
	}
	next := p.src[p.i+1]
	if isLetter(next) || next >= 128 {
		return 0, 0, false
	}
	return next, 2, true
}

func (p *parser) unexpected(kind byte, n int) error {
	return p.fail(fmt.Sprintf("unexpected control '%s'", ctrlText(kind, n)))
}

func (p *parser) readName(allowEOF bool) (Name, byte, int, error) {
	start := p.i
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
		raw := p.src[start:p.i]
		return Name(decodeAt(trimWS(raw))), kind, n, nil
	}
	if !allowEOF {
		return "", 0, 0, p.fail("unterminated name")
	}
	return Name(decodeAt(trimWS(p.src[start:p.i]))), 0, 0, nil
}

func (p *parser) parseModSeg(opt qOpt) (rawMod ModulePath, leadingRoot bool, explicitMod bool, name Name, kind byte, n int, err error) {
	first, k, n1, err := p.readName(opt.allowEOF)
	if err != nil {
		return nil, false, false, "", 0, 0, err
	}
	if k != '/' || n1 != 2 {
		if first != "" && !opt.fileName && isRelName(first) {
			return nil, false, false, "", 0, 0, p.fail("relative module name")
		}
		return nil, false, false, first, k, n1, nil
	}
	explicitMod = true
	if first == "" {
		leadingRoot = true
	} else {
		if !opt.dotOK && isRelName(first) {
			return nil, false, false, "", 0, 0, p.fail("relative module name")
		}
		rawMod = append(rawMod, first)
	}
	kind, n = k, n1
	for kind == '/' && n == 2 {
		p.i += n
		if opt.allowEOF && p.i >= len(p.src) {
			return nil, false, false, "", 0, 0, p.fail("empty name")
		}
		seg, k2, n2, err := p.readName(opt.allowEOF)
		if err != nil {
			return nil, false, false, "", 0, 0, err
		}
		if seg == "" {
			return nil, false, false, "", 0, 0, p.fail("empty name")
		}
		if k2 == '/' && n2 == 2 {
			if !opt.dotOK && isRelName(seg) {
				return nil, false, false, "", 0, 0, p.fail("relative module name")
			}
			rawMod = append(rawMod, seg)
			kind, n = k2, n2
			continue
		}
		if !opt.fileName && isRelName(seg) {
			return nil, false, false, "", 0, 0, p.fail("relative module name")
		}
		return rawMod, leadingRoot, true, seg, k2, n2, nil
	}
	return nil, false, false, "", 0, 0, p.fail("empty name")
}

func (p *parser) parseQName(opt qOpt) (ChunkRef, byte, int, error) {
	var labels []Label
	segOpt := opt
	segOpt.fileName = false
	rawMod, leadingRoot, explicitMod, name, kind, n, err := p.parseModSeg(segOpt)
	if err != nil {
		return ChunkRef{}, 0, 0, err
	}
	for n == 2 && kind == ':' {
		if name == "" {
			return ChunkRef{}, 0, 0, p.fail("empty name")
		}
		var labelMod ModulePath
		if explicitMod {
			labelMod, err = resolveRelModule(opt.blockMod, rawMod, leadingRoot)
			if err != nil {
				return ChunkRef{}, 0, 0, p.fail(err.Error())
			}
		} else if len(labels) == 0 {
			if opt.inBodyOrFilter {
				labelMod = copyModule(opt.blockMod)
			}
		} else {
			labelMod = copyModule(labels[len(labels)-1].Module)
		}
		labels = append(labels, Label{
			Module:      labelMod,
			ExplicitMod: explicitMod,
			Name:        name,
		})
		p.i += n
		rawMod, leadingRoot, explicitMod, name, kind, n, err = p.parseModSeg(segOpt)
		if err != nil {
			return ChunkRef{}, 0, 0, err
		}
	}
	if name == "" && (len(labels) > 0 || explicitMod) {
		return ChunkRef{}, 0, 0, p.fail("empty name")
	}
	var chunkMod ModulePath
	if explicitMod {
		chunkMod, err = resolveRelModule(opt.blockMod, rawMod, leadingRoot)
		if err != nil {
			return ChunkRef{}, 0, 0, p.fail(err.Error())
		}
	}
	return ChunkRef{
		Labels:      labels,
		Module:      chunkMod,
		ExplicitMod: explicitMod,
		Chunk:       name,
	}, kind, n, nil
}

func (p *parser) parseFilterList(allowEOF bool, inBody bool, blockMod ModulePath) ([]Filter, byte, int, error) {
	var filters []Filter
	for {
		ref, kind, n, err := p.parseQName(qOpt{
			allowEOF:       allowEOF,
			dotOK:          inBody,
			inBodyOrFilter: inBody,
			blockMod:       blockMod,
		})
		if err != nil {
			return nil, 0, 0, err
		}
		if ref.Chunk == "" {
			return nil, 0, 0, p.fail("empty name")
		}
		if ref.Chunk == ".meta" {
			return nil, 0, 0, p.fail("'.meta' cannot be referred to")
		}
		var view []ViewOp
		for isViewOp(kind, n) {
			op := kind
			p.i += n
			operand, k2, n2, err := p.readName(allowEOF)
			if err != nil {
				return nil, 0, 0, err
			}
			if operand == "" {
				return nil, 0, 0, p.fail("empty name")
			}
			view = append(view, ViewOp{Kind: viewKind(op), Name: operand})
			kind, n = k2, n2
		}
		filters = append(filters, Filter{Ref: ref, View: view})
		if kind == '|' && n == 2 {
			p.i += n
			continue
		}
		return filters, kind, n, nil
	}
}

func (p *parser) consumeLayout() {
	if p.i < len(p.src) && p.src[p.i] == '\r' {
		p.i++
		if p.i < len(p.src) && p.src[p.i] == '\n' {
			p.i++
		}
		return
	}
	if p.i < len(p.src) && p.src[p.i] == '\n' {
		p.i++
	}
}

func (p *parser) parseInnerRef(blockMod ModulePath, noPropagate, declare bool) (*Ref, error) {
	refLine := p.line()
	ref, kind, n, err := p.parseQName(qOpt{
		dotOK:          true,
		inBodyOrFilter: true,
		blockMod:       blockMod,
	})
	if err != nil {
		return nil, err
	}
	var filters []Filter
	if kind == '|' && n == 2 {
		p.i += n
		filters, kind, n, err = p.parseFilterList(false, true, blockMod)
		if err != nil {
			return nil, err
		}
	}
	if ref.Chunk == "" && (len(filters) == 0 || noPropagate || declare) {
		return nil, p.fail("empty name")
	}
	if ref.Chunk == ".meta" {
		return nil, p.failAt(refLine, "'.meta' cannot be referred to")
	}
	if declare {
		if len(ref.Labels) == 0 {
			if !modulesEqual(ref.Module, blockMod) {
				return nil, p.failAt(refLine, "declared chunk must belong to the block's module")
			}
		} else if !modulesEqual(ref.Labels[0].Module, blockMod) {
			return nil, p.failAt(refLine, "declared chunk's leftmost label must belong to the block's module")
		}
	}
	if _, end := isEndControl(kind, n); end {
		return nil, p.fail("unterminated block")
	}
	if kind != '>' || n != 2 {
		return nil, p.unexpected(kind, n)
	}
	p.i += n
	return &Ref{
		ChunkRef:    ref,
		Filters:     filters,
		NoPropagate: noPropagate,
		Declare:     declare,
	}, nil
}

func (p *parser) parseBody(blockMod ModulePath) (body, error) {
	var b body
	var text strings.Builder
	for {
		if p.i >= len(p.src) {
			return body{}, p.fail("unterminated block")
		}
		kind, n, ok := p.atControl()
		if !ok {
			text.WriteByte(p.src[p.i])
			p.i++
			continue
		}
		if n == 2 && kind == '@' {
			text.WriteByte('@')
			p.i += 2
			continue
		}
		if exported, end := isEndControl(kind, n); end {
			b.endContent(&text)
			b.exported = exported
			p.i += n
			return b, nil
		}
		switch kind {
		case '<':
			b.flush(&text)
			p.i += n
			ref, err := p.parseInnerRef(blockMod, false, false)
			if err != nil {
				return body{}, err
			}
			b.parts = append(b.parts, Part{Ref: ref})
		case '`', '!':
			p.i += n
			kNext, nNext, okNext := p.atControl()
			if !okNext || nNext != 2 || kNext != '<' {
				return body{}, p.unexpected(kind, 2)
			}
			b.flush(&text)
			p.i += nNext
			ref, err := p.parseInnerRef(blockMod, kind == '`', kind == '!')
			if err != nil {
				return body{}, err
			}
			b.parts = append(b.parts, Part{Ref: ref})
		case '|':
			b.endContent(&text)
			p.i += n
			filters, k2, n2, err := p.parseFilterList(false, true, blockMod)
			if err != nil {
				return body{}, err
			}
			b.filters = filters
			if (k2 == '~' || k2 == '?') && n2 == 2 {
				p.i += n2
				b.items, b.defines, b.exported, err = p.parseItems(k2, blockMod)
				if err != nil {
					return body{}, err
				}
				return b, nil
			}
			if exported, end := isEndControl(k2, n2); end {
				b.exported = exported
				p.i += n2
				return b, nil
			}
			return body{}, p.unexpected(k2, n2)
		case '~', '?':
			b.endContent(&text)
			p.i += n
			var err error
			b.items, b.defines, b.exported, err = p.parseItems(kind, blockMod)
			if err != nil {
				return body{}, err
			}
			return b, nil
		default:
			return body{}, p.unexpected(kind, n)
		}
	}
}

func (b *body) flush(text *strings.Builder) {
	if text.Len() == 0 {
		return
	}
	b.parts = append(b.parts, Part{Text: text.String()})
	text.Reset()
}

func (b *body) endContent(text *strings.Builder) {
	s := text.String()
	switch {
	case strings.HasSuffix(s, "\r\n"):
		s = s[:len(s)-2]
	case strings.HasSuffix(s, "\n"):
		s = s[:len(s)-1]
	default:
		b.flush(text)
		return
	}
	b.endsLine = true
	text.Reset()
	text.WriteString(s)
	b.flush(text)
}

func (p *parser) parseItems(mark byte, blockMod ModulePath) ([]Item, []Item, bool, error) {
	var items, defines []Item
	for {
		var (
			it   Item
			kind byte
			n    int
			err  error
		)
		if mark == '?' {
			var name Name
			name, kind, n, err = p.readName(false)
			if err != nil {
				return nil, nil, false, err
			}
			if name == "" {
				return nil, nil, false, p.fail("empty name")
			}
			if isRelName(name) {
				return nil, nil, false, p.fail("relative module name")
			}
			if kind == '/' && n == 2 {
				return nil, nil, false, p.fail("cannot specify module when defining an item")
			}
			it = Item{Module: copyModule(blockMod), Name: name}
			defines = append(defines, it)
		} else {
			var (
				rawMod      ModulePath
				leadingRoot bool
				explicitMod bool
				name        Name
			)
			rawMod, leadingRoot, explicitMod, name, kind, n, err = p.parseModSeg(qOpt{dotOK: true})
			if err != nil {
				return nil, nil, false, err
			}
			if name == "" {
				return nil, nil, false, p.fail("empty name")
			}
			var itemMod ModulePath
			if explicitMod {
				itemMod, err = resolveRelModule(blockMod, rawMod, leadingRoot)
				if err != nil {
					return nil, nil, false, p.fail(err.Error())
				}
			}
			it = Item{Module: itemMod, ExplicitMod: explicitMod, Name: name}
		}
		items = append(items, it)
		exported, end := isEndControl(kind, n)
		if !end && ((kind != '~' && kind != '?') || n != 2) {
			return nil, nil, false, p.unexpected(kind, n)
		}
		p.i += n
		if end {
			return items, defines, exported, nil
		}
		mark = kind
	}
}

func (p *parser) parseBlock() (Block, error) {
	startLine := p.line()
	// Caller is positioned at "@<".
	p.i += 2
	ref, kind, n, err := p.parseQName(qOpt{})
	if err != nil {
		return Block{}, err
	}
	if ref.Chunk == "" {
		return Block{}, p.fail("empty name")
	}
	if ref.Chunk == ".meta" && len(ref.Labels) > 0 {
		return Block{}, p.failAt(startLine, "'.meta' cannot be specialized")
	}
	if n != 2 || (kind != '=' && kind != '+') {
		if n == 0 {
			return Block{}, p.fail("unterminated block")
		}
		return Block{}, p.unexpected(kind, n)
	}
	if ref.Chunk == ".meta" && kind == '+' {
		return Block{}, p.fail("'.meta' is paired only with @=")
	}
	return p.finishBlock(ref, Op(kind), false, startLine)
}

func (p *parser) finishBlock(ref ChunkRef, op Op, isFile bool, startLine int) (Block, error) {
	p.i += 2
	p.consumeLayout()
	b, err := p.parseBody(ref.module())
	if err != nil {
		return Block{}, err
	}
	if !isFile && ref.Chunk == ".meta" {
		if len(b.filters) > 0 {
			return Block{}, p.failAt(startLine, "'.meta' cannot have filters")
		}
		if len(b.items) > 0 {
			return Block{}, p.failAt(startLine, "'.meta' cannot carry items")
		}
		text, err := metaTextFromParts(b.parts)
		if err != nil {
			return Block{}, p.failAt(startLine, err.Error())
		}
		if _, err := parseMetaJSON(text); err != nil {
			return Block{}, p.failAt(startLine, fmt.Sprintf("invalid '.meta' JSON: %v", err))
		}
	}
	return Block{
		Ref:       ref,
		Op:        op,
		Exported:  b.exported,
		Parts:     b.parts,
		Filters:   b.filters,
		Items:     b.items,
		Defines:   b.defines,
		EndsLine:  b.endsLine,
		StartLine: startLine,
		EndLine:   p.line(),
	}, nil
}

func (p *parser) parseFile(executable bool) (Block, error) {
	startLine := p.line()
	p.i += 2
	rawMod, _, explicitMod, path, kind, n, err := p.parseModSeg(qOpt{fileName: true})
	if err != nil {
		return Block{}, err
	}
	if kind == ':' && n == 2 {
		return Block{}, p.fail("files cannot be specialized")
	}
	if path == "" {
		return Block{}, p.fail("empty name")
	}
	if path == ".meta" {
		return Block{}, p.fail("files cannot use '.meta'")
	}
	if err := validFilePath(string(path)); err != nil {
		return Block{}, p.fail(err.Error())
	}
	if kind == '+' && n == 2 {
		return Block{}, p.fail("files are paired only with @=")
	}
	if n != 2 || kind != '=' {
		if n == 0 {
			return Block{}, p.fail("unterminated block")
		}
		return Block{}, p.unexpected(kind, n)
	}
	ref := ChunkRef{
		Module:      rawMod,
		ExplicitMod: explicitMod,
		Chunk:       path,
	}
	b, err := p.finishBlock(ref, Op(kind), true, startLine)
	if err != nil {
		return Block{}, err
	}
	b.IsFile = true
	b.Path = path
	b.Executable = executable
	return b, nil
}

func (p *parser) skipToControl() {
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
		return
	}
}

func (a *Archive) Text() string {
	var b strings.Builder
	for _, bl := range a.Blocks {
		b.WriteString(bl.Comment)
		b.WriteString(bl.Raw)
	}
	b.WriteString(a.Trailing)
	return b.String()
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
		s.blockMod = ref.module()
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

func metaTextFromParts(parts []Part) (string, error) {
	var sb strings.Builder
	for _, pt := range parts {
		if pt.Ref != nil {
			return "", fmt.Errorf("'.meta' cannot contain chunk references")
		}
		sb.WriteString(pt.Text)
	}
	return sb.String(), nil
}

func parseMetaJSON(text string) (moduleMeta, error) {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "{") {
		return moduleMeta{}, fmt.Errorf("expected a JSON object")
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	var raw map[string]json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		return moduleMeta{}, err
	}
	if raw == nil {
		return moduleMeta{}, fmt.Errorf("expected a JSON object")
	}
	if dec.More() {
		return moduleMeta{}, fmt.Errorf("trailing data")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return moduleMeta{}, fmt.Errorf("trailing data")
	}
	var m moduleMeta
	for k, v := range raw {
		vt := bytes.TrimSpace(v)
		switch k {
		case "description":
			if bytes.Equal(vt, []byte("null")) {
				return moduleMeta{}, fmt.Errorf("field 'description' must be a string")
			}
			if err := json.Unmarshal(vt, &m.Description); err != nil {
				return moduleMeta{}, err
			}
		case "exported":
			if bytes.Equal(vt, []byte("null")) {
				return moduleMeta{}, fmt.Errorf("field 'exported' must be a boolean")
			}
			if err := json.Unmarshal(vt, &m.Exported); err != nil {
				return moduleMeta{}, err
			}
		default:
			return moduleMeta{}, fmt.Errorf("unknown field %q", k)
		}
	}
	return m, nil
}

func isLetter(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func isWS(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func isEndControl(kind byte, n int) (exported bool, ok bool) {
	if n == 1 {
		return true, true
	}
	if n != 2 {
		return false, false
	}
	switch kind {
	case ' ', '\t', '\n', '\r':
		return true, true
	case '.':
		return false, true
	default:
		return false, false
	}
}

func ctrlText(kind byte, n int) string {
	if n == 1 {
		return "@"
	}
	return "@" + string(rune(kind))
}

func trimWS(b []byte) []byte {
	i := 0
	j := len(b)
	for i < j && isWS(b[i]) {
		i++
	}
	for j > i && isWS(b[j-1]) {
		j--
	}
	return b[i:j]
}

func decodeAt(b []byte) string {
	var sb strings.Builder
	for i := 0; i < len(b); i++ {
		if b[i] == '@' && i+1 < len(b) && b[i+1] == '@' {
			sb.WriteByte('@')
			i++
			continue
		}
		sb.WriteByte(b[i])
	}
	return sb.String()
}

func isViewOp(kind byte, n int) bool {
	return n == 2 && (kind == '+' || kind == '-')
}

func viewKind(kind byte) ViewOpKind {
	if kind == '+' {
		return ViewAdd
	}
	return ViewSub
}

func ParseArchive(src []byte, file string) (*Archive, error) {
	p := &parser{src: src, file: file}
	var blocks []Block
	for {
		commentStart := p.i
		p.skipToControl()
		if p.i >= len(p.src) {
			return &Archive{
				Blocks:   blocks,
				Trailing: string(src[commentStart:]),
				Source:   file,
			}, nil
		}
		kind, n, _ := p.atControl()
		comment := string(src[commentStart:p.i])
		rawStart := p.i
		var (
			b   Block
			err error
		)
		switch kind {
		case '<':
			b, err = p.parseBlock()
		case '[':
			b, err = p.parseFile(false)
		case '(':
			b, err = p.parseFile(true)
		default:
			return nil, p.unexpected(kind, n)
		}
		if err != nil {
			return nil, err
		}
		b.Comment = comment
		b.Raw = string(src[rawStart:p.i])
		b.Source = file
		b.EndLine = p.line()
		blocks = append(blocks, b)
	}
}

func parseExprInScope(s string, allowPipeline bool, scopeMod ModulePath, allowRel bool) (ChunkRef, []Filter, error) {
	p := &parser{src: []byte(s), expr: true}
	ref, kind, n, err := p.parseQName(qOpt{
		allowEOF:       true,
		dotOK:          allowRel,
		inBodyOrFilter: allowRel,
		blockMod:       scopeMod,
	})
	if err != nil {
		return ChunkRef{}, nil, err
	}
	var filters []Filter
	if kind == '|' && n == 2 {
		if !allowPipeline {
			return ChunkRef{}, nil, p.unexpected(kind, n)
		}
		p.i += n
		filters, kind, n, err = p.parseFilterList(true, allowRel, scopeMod)
		if err != nil {
			return ChunkRef{}, nil, err
		}
	}
	if n != 0 {
		return ChunkRef{}, nil, p.unexpected(kind, n)
	}
	if ref.Chunk == "" && len(filters) == 0 {
		return ChunkRef{}, nil, p.fail("empty name")
	}
	if ref.Chunk == ".meta" {
		return ChunkRef{}, nil, p.fail("'.meta' cannot be referred to")
	}
	if p.i != len(p.src) {
		return ChunkRef{}, nil, p.unexpected(kind, n)
	}
	return ref, filters, nil
}

func parseExpr(s string, allowPipeline bool) (ChunkRef, []Filter, error) {
	return parseExprInScope(s, allowPipeline, nil, false)
}

func ParsePrint(s string) (ChunkRef, []Filter, error) {
	return parseExpr(s, true)
}

func ParsePrintInScope(s string, scopeMod ModulePath) (ChunkRef, []Filter, error) {
	return parseExprInScope(s, true, scopeMod, true)
}

func ParseChunkRef(s string) (ChunkRef, error) {
	ref, filters, err := parseExpr(s, false)
	if err != nil {
		return ChunkRef{}, err
	}
	if len(filters) != 0 || ref.Chunk == "" {
		return ChunkRef{}, &ParseError{Msg: "empty name", Expr: true}
	}
	return ref, nil
}

func ParseChunkRefInScope(s string, scopeMod ModulePath) (ChunkRef, error) {
	ref, filters, err := parseExprInScope(s, false, scopeMod, true)
	if err != nil {
		return ChunkRef{}, err
	}
	if len(filters) != 0 || ref.Chunk == "" {
		return ChunkRef{}, &ParseError{Msg: "empty name", Expr: true}
	}
	return ref, nil
}

func ParseModulePath(s string) (ModulePath, error) {
	if s == "/" || s == "@/" {
		return nil, nil
	}
	p := &parser{src: []byte(s), expr: true}
	rawMod, _, _, last, _, n, err := p.parseModSeg(qOpt{allowEOF: true})
	if err != nil {
		return nil, err
	}
	if n != 0 || p.i != len(p.src) {
		return nil, p.fail("unexpected control")
	}
	if last == "" {
		return nil, p.fail("empty name")
	}
	return append(rawMod, last), nil
}

func ParseItem(s string) (Item, error) {
	if s == "" {
		return Item{}, &ParseError{Msg: "empty name", Expr: true}
	}
	p := &parser{src: []byte(s), expr: true}
	rawMod, _, explicitMod, name, kind, n, err := p.parseModSeg(qOpt{allowEOF: true})
	if err != nil {
		return Item{}, err
	}
	if n != 0 || p.i != len(p.src) {
		return Item{}, p.unexpected(kind, n)
	}
	if name == "" {
		return Item{}, p.fail("empty name")
	}
	return Item{Module: rawMod, ExplicitMod: explicitMod, Name: name}, nil
}

func ParseItemInScope(s string, scopeMod ModulePath) (Item, error) {
	if s == "" {
		return Item{}, &ParseError{Msg: "empty name", Expr: true}
	}
	p := &parser{src: []byte(s), expr: true}
	rawMod, leadingRoot, explicitMod, name, kind, n, err := p.parseModSeg(qOpt{allowEOF: true, dotOK: true})
	if err != nil {
		return Item{}, err
	}
	if n != 0 || p.i != len(p.src) {
		return Item{}, p.unexpected(kind, n)
	}
	if name == "" {
		return Item{}, p.fail("empty name")
	}
	var itemMod ModulePath
	if explicitMod {
		itemMod, err = resolveRelModule(scopeMod, rawMod, leadingRoot)
		if err != nil {
			return Item{}, p.fail(err.Error())
		}
	}
	return Item{Module: itemMod, ExplicitMod: explicitMod, Name: name}, nil
}

func ParseMappingPath(spec string) (mod ModulePath, relPath string, trailingSlash bool, err error) {
	if spec == "" {
		return nil, "", false, fmt.Errorf("invalid file path ''")
	}
	p := &parser{src: []byte(spec), expr: true}
	rawMod, _, _, name, kind, n, err := p.parseModSeg(qOpt{allowEOF: true, fileName: true})
	if err != nil {
		return nil, "", false, err
	}
	if n != 0 || p.i != len(p.src) {
		return nil, "", false, p.unexpected(kind, n)
	}
	rel, hasSlash := strings.CutSuffix(string(name), "/")
	if rel == ".meta" {
		return nil, "", false, fmt.Errorf("files cannot use '.meta'")
	}
	if err := validFilePath(rel); err != nil {
		return nil, "", false, err
	}
	return rawMod, rel, hasSlash, nil
}

func ParseMappingPathInScope(spec string, scopeMod ModulePath) (mod ModulePath, relPath string, trailingSlash bool, err error) {
	if spec == "" {
		return nil, "", false, fmt.Errorf("invalid file path ''")
	}
	p := &parser{src: []byte(spec), expr: true}
	rawMod, leadingRoot, explicitMod, name, kind, n, err := p.parseModSeg(qOpt{allowEOF: true, dotOK: true, fileName: true})
	if err != nil {
		return nil, "", false, err
	}
	if n != 0 || p.i != len(p.src) {
		return nil, "", false, p.unexpected(kind, n)
	}
	var resolvedMod ModulePath
	if explicitMod {
		resolvedMod, err = resolveRelModule(scopeMod, rawMod, leadingRoot)
		if err != nil {
			return nil, "", false, p.fail(err.Error())
		}
	}
	rel, hasSlash := strings.CutSuffix(string(name), "/")
	if rel == ".meta" {
		return nil, "", false, fmt.Errorf("files cannot use '.meta'")
	}
	if err := validFilePath(rel); err != nil {
		return nil, "", false, err
	}
	return resolvedMod, rel, hasSlash, nil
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
