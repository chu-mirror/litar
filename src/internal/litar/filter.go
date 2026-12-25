package litar

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

type viewFile struct {
	module     ModulePath
	path       string
	executable bool
	origin     string
	archive    bool
	dir        bool
	readOnly   bool
	body       []byte
	mtime      time.Time
	// ino is assigned once for the mount. A fresh number on each
	// lookup makes tools treat the file as replaced mid-invocation.
	ino uint64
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

func (e *Evaluator) tangle(files []viewFile) error {
	for i := range files {
		switch {
		case files[i].archive:
			data, err := e.readFileChunk(files[i].module, Name(files[i].path))
			if err != nil {
				return err
			}
			files[i].body = data
		case files[i].dir:
			st, statErr := os.Stat(files[i].origin)
			if statErr == nil && !st.IsDir() {
				err := fmt.Errorf("'%s' is not a directory", files[i].origin)
				e.noteErr(err)
				return err
			}
			if files[i].readOnly {
				if statErr != nil {
					err := fmt.Errorf("could not read '%s'", files[i].origin)
					e.noteErr(err)
					return err
				}
			} else if err := os.MkdirAll(files[i].origin, 0o755); err != nil {
				err = fmt.Errorf("could not create '%s'", files[i].origin)
				e.noteErr(err)
				return err
			}
		default:
			st, err := os.Stat(files[i].origin)
			if err != nil {
				err = fmt.Errorf("could not read '%s'", files[i].origin)
				e.noteErr(err)
				return err
			}
			if st.IsDir() {
				files[i].dir = true
			}
		}
	}
	return nil
}

func (e *Evaluator) RunCommand(command string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	defer func() {
		e.mu.Lock()
		fc := e.fuse
		e.fuse = nil
		e.mu.Unlock()
		if fc != nil {
			fc.close()
		}
	}()
	if e.na.err != nil {
		return 1, e.na.err
	}
	files, err := e.na.scopeFor(nil).applyView([]ViewOp{{Kind: ViewAdd, Name: "/"}})
	if err != nil {
		return 1, err
	}
	if err := e.tangle(files); err != nil {
		return 1, err
	}
	slot := commandSlotKey(e.composer, e.node, files)
	mnt, err := e.mountView(slot, files)
	if err != nil {
		return 1, err
	}
	defer mnt.close()

	// The child must not enter the mount before exec. Until exec it shares
	// memory with this process, whose FUSE server answers the chdir;
	// a stop-the-world in between waits for the forking thread forever.
	cmd := exec.Command("/bin/sh", "-c", `cd "$0" && exec /bin/sh -c "$1"`, mnt.dir, command)
	cmd.Env = filterEnv()
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		if _, ok := err.(*exec.ExitError); ok {
			return exitStatus(err), nil
		}
		return 1, err
	}
	return 0, nil
}

func validFilePath(p string) error {
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "\x00") {
		return fmt.Errorf("invalid file path '%s'", p)
	}
	for _, c := range strings.Split(p, "/") {
		if c == "" || c == "." || c == ".." {
			return fmt.Errorf("invalid file path '%s'", p)
		}
	}
	return nil
}

func parseShebang(script string) (interp, arg string, hasArg, ok bool) {
	if len(script) < 2 || script[0] != '#' || script[1] != '!' {
		return "", "", false, false
	}
	i := 2
	for i < len(script) && (script[i] == ' ' || script[i] == '\t') {
		i++
	}
	interp, i = shebangWord(script, i)
	if interp == "" {
		return "", "", false, false
	}
	if i < len(script) && script[i] == '\r' {
		i++
	}
	if i >= len(script) || script[i] == '\n' {
		return interp, "", false, true
	}
	for i < len(script) && (script[i] == ' ' || script[i] == '\t') {
		i++
	}
	if i >= len(script) || script[i] == '\n' || script[i] == '\r' {
		return interp, "", false, true
	}
	end := strings.IndexByte(script[i:], '\n')
	if end < 0 {
		end = len(script) - i
	}
	arg = strings.TrimRight(script[i:i+end], " \t\r")
	return interp, arg, true, true
}

func shebangWord(script string, i int) (string, int) {
	start := i
	for i < len(script) && script[i] != ' ' && script[i] != '\t' && script[i] != '\n' && script[i] != '\r' {
		i++
	}
	return stripCR(script[start:i]), i
}

func stripCR(s string) string {
	if strings.HasSuffix(s, "\r") {
		return strings.TrimSuffix(s, "\r")
	}
	return s
}

func executeFilter(ev *Evaluator, script, input, filterName string, evalMod ModulePath, view []ViewOp) (string, error) {
	interp, arg, hasArg, ok := parseShebang(script)
	if !ok {
		return "", fmt.Errorf("filter '%s' has no shebang", filterName)
	}
	files, err := ev.na.scopeFor(evalMod).applyView(view)
	if err != nil {
		return "", err
	}
	if err := ev.tangle(files); err != nil {
		return "", err
	}
	key, keyed := filterKey(script, input, files)
	if keyed {
		if out, ok := readCachedOutput(key); ok {
			return out, nil
		}
	}
	var scriptPath string
	scriptFile, err := os.CreateTemp("", "litar-script-*")
	if err != nil {
		return "", fmt.Errorf("filter '%s' exited with status 1", filterName)
	}
	scriptPath = scriptFile.Name()
	if _, err := scriptFile.WriteString(script); err != nil {
		scriptFile.Close()
		os.Remove(scriptPath)
		return "", fmt.Errorf("filter '%s' exited with status 1", filterName)
	}
	scriptFile.Close()
	defer os.Remove(scriptPath)

	slot := viewSlotKey(ev.composer, ev.node, filterName, evalMod, view, files)
	mnt, err := ev.mountView(slot, files)
	if err != nil {
		return "", err
	}
	defer mnt.close()

	args := []string{interp, scriptPath}
	if hasArg {
		args = []string{interp, arg, scriptPath}
	}
	// The child must not enter the mount before exec. Until exec it shares
	// memory with this process, whose FUSE server answers the chdir;
	// a stop-the-world in between waits for the forking thread forever.
	cmd := exec.Command("/bin/sh", append([]string{"-c", `cd "$0" && exec "$@"`, mnt.dir}, args...)...)
	cmd.Env = filterEnv()
	cmd.Stderr = ev.stderr
	stderr := &countingWriter{w: ev.stderr}
	if keyed {
		cmd.Stderr = stderr
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", fmt.Errorf("filter '%s' exited with status 1", filterName)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", fmt.Errorf("filter '%s' exited with status 1", filterName)
	}
	if err := cmd.Start(); err != nil {
		code := 1
		if os.IsNotExist(err) {
			code = 127
		}
		return "", fmt.Errorf("filter '%s' exited with status %d", filterName, code)
	}
	var out bytes.Buffer
	copyDone := make(chan struct{})
	go func() {
		_, _ = io.Copy(&out, stdout)
		close(copyDone)
	}()
	_, _ = io.Copy(stdin, strings.NewReader(input))
	_ = stdin.Close()
	waitErr := cmd.Wait()
	<-copyDone
	if waitErr != nil {
		return "", fmt.Errorf("filter '%s' exited with status %d", filterName, exitStatus(waitErr))
	}
	if keyed && stderr.n == 0 {
		writeCachedOutput(key, out.String())
	}
	return out.String(), nil
}

func exitStatus(err error) int {
	code := 1
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
		if code < 0 {
			if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
				code = 128 + int(ws.Signal())
			} else {
				code = 1
			}
		}
	}
	return code
}

func viewSlotKey(composer, node, filterName string, evalMod ModulePath, view []ViewOp, files []viewFile) string {
	h := sha256.New()
	modStr := formatModule(evalMod)
	fmt.Fprintf(h, "litar view 2\n%d:%s\n%d:%s\n%d:%s\n%d:%s\n",
		len(composer), composer, len(node), node, len(filterName), filterName, len(modStr), modStr)
	for _, op := range view {
		fmt.Fprintf(h, "%d:%d:%s\n", op.Kind, len(op.Name), op.Name)
	}
	for _, f := range files {
		if !f.archive {
			fmt.Fprintf(h, "map:%d:%s:%d:%s:%t:%t\n",
				len(f.path), f.path, len(f.origin), f.origin, f.dir, f.readOnly)
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:24]
}

func commandSlotKey(composer, node string, files []viewFile) string {
	h := sha256.New()
	fmt.Fprintf(h, "litar command 2\n%d:%s\n%d:%s\n",
		len(composer), composer, len(node), node)
	for _, f := range files {
		if !f.archive {
			fmt.Fprintf(h, "map:%d:%s:%d:%s:%t:%t\n",
				len(f.path), f.path, len(f.origin), f.origin, f.dir, f.readOnly)
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:24]
}
