package litar

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
)

const missingAction = "missing -p, --print, -l, --literal, -e, --effective, -d, --depend, -r, --reference, -c, --command, or -a, --agent"

var modeOrder = []string{
	"print", "literal", "effective", "depend", "reference", "command", "agent",
}

type Options struct {
	Agent     bool
	File      string
	Literal   string
	Effective string
	Depend    string
	Reference string
	Print     string
	Command   string
	Map       []string
}

func Main(opts Options) int {
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		sig := <-sigs
		DetachMounts()
		os.Exit(128 + int(sig.(syscall.Signal)))
	}()
	initFilterCache()
	return run(opts, os.Stdin, os.Stdout, os.Stderr)
}

func run(opts Options, stdin io.Reader, stdout, stderr io.Writer) int {
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "Error: "+format+"\n", a...)
		return 1
	}
	var mode, operand string
	operands := map[string]string{
		"print":     opts.Print,
		"literal":   opts.Literal,
		"effective": opts.Effective,
		"depend":    opts.Depend,
		"reference": opts.Reference,
		"command":   opts.Command,
	}
	for _, name := range modeOrder {
		given := operands[name] != ""
		if name == "agent" {
			given = opts.Agent
		}
		if !given {
			continue
		}
		if mode != "" {
			return fail("cannot combine %s and %s", mode, name)
		}
		mode, operand = name, operands[name]
	}
	if mode == "" {
		return fail("%s", missingAction)
	}
	if len(opts.Map) > 0 && mode != "command" && mode != "print" {
		return fail("cannot use -m, --map with %s", mode)
	}

	archive := opts.File
	sawFile := archive != ""
	if mode != "agent" && !sawFile {
		return fail("missing -f, --file")
	}

	cliMaps, err := parseCLIMappings(opts.Map)
	if err != nil {
		return fail("%s", err.Error())
	}
	var (
		world *World
		node  string
	)
	if sawFile {
		var err error
		world, node, err = FindArchive(archive)
		if err != nil {
			return fail("%s", err.Error())
		}
	}

	if mode == "agent" {
		ag := newAgent()
		if world != nil {
			ag.addWorld(world)
		}
		err := ag.serve(context.Background())
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) {
			return fail("%s", err.Error())
		}
		return 0
	}

	if mode == "command" {
		code, err := runCommand(world, node, operand, cliMaps, stdin, stdout, stderr)
		if err != nil {
			return fail("%s", err.Error())
		}
		return code
	}

	text, err := dispatch(world, node, mode, operand, cliMaps, stderr)
	if err != nil {
		return fail("%s", err.Error())
	}
	if _, err := io.WriteString(stdout, text); err != nil {
		return fail("could not write output")
	}
	return 0
}

func newNodeEvaluator(world *World, node string, cliMaps []Mapping, stderr io.Writer) (*Evaluator, error) {
	var (
		n   *Node
		err error
	)
	if node == "" {
		n, err = world.root()
	} else {
		n, err = world.lookup(node)
	}
	if err != nil {
		return nil, err
	}
	chain, maps, err := world.chainAndMappings(n)
	if err != nil {
		return nil, err
	}
	maps = append(maps, cliMaps...)
	ev := NewEvaluator(chain, maps, stderr)
	ev.setIdentity(world.Composer, n.pathString())
	return ev, nil
}

func dispatch(world *World, node, mode, operand string, cliMaps []Mapping, stderr io.Writer) (string, error) {
	if mode == "print" {
		ref, filters, err := ParsePrint(operand)
		if err != nil {
			return "", err
		}
		ev, err := newNodeEvaluator(world, node, cliMaps, stderr)
		if err != nil {
			return "", err
		}
		return ev.Eval(ref, filters)
	}
	if node == "" {
		var err error
		node, err = world.rootName()
		if err != nil {
			return "", err
		}
	}
	chain, err := world.Chain(node)
	if err != nil {
		return "", err
	}
	switch mode {
	case "literal":
		ref, err := ParseChunkRef(operand)
		if err != nil {
			return "", err
		}
		return Literal(chain, ref)
	case "effective":
		ref, err := ParseChunkRef(operand)
		if err != nil {
			return "", err
		}
		return Effective(chain, ref)
	case "depend":
		ref, err := ParseChunkRef(operand)
		if err != nil {
			return "", err
		}
		return Depend(chain, ref), nil
	case "reference":
		item, err := ParseItem(operand)
		if err != nil {
			return "", err
		}
		return Refer(chain, item), nil
	default:
		return "", fmt.Errorf("unknown option '%s'", mode)
	}
}

func parseCLIMappings(specs []string) ([]Mapping, error) {
	if len(specs) == 0 {
		return nil, nil
	}
	out := make([]Mapping, 0, len(specs))
	for _, spec := range specs {
		pathSpec, origin, ok := strings.Cut(spec, "=")
		if !ok || pathSpec == "" || origin == "" {
			return nil, fmt.Errorf("invalid mapping '%s'", spec)
		}
		mod, relPath, trailingSlash, err := ParseMappingPath(pathSpec)
		if err != nil {
			return nil, err
		}
		absOrigin, err := filepath.Abs(origin)
		if err != nil {
			return nil, err
		}
		out = append(out, Mapping{
			PathSpec:      pathSpec,
			Module:        mod,
			RelPath:       relPath,
			TrailingSlash: trailingSlash,
			Exported:      true,
			Origin:        absOrigin,
			OriginSpec:    origin,
		})
	}
	return out, nil
}

func runCommand(world *World, node, command string, cliMaps []Mapping, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	ev, err := newNodeEvaluator(world, node, cliMaps, stderr)
	if err != nil {
		return 1, err
	}
	return ev.RunCommand(command, stdin, stdout, stderr)
}
