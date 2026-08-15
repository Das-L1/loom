// Package script runs user-written Python and JavaScript as graph nodes, and
// works out what ports that code needs.
//
// The contract is the same in both languages and is deliberately tiny: the
// script receives a value named `inp` and fills one named `out`. Everything the
// editor needs -- which ports to draw, what to pass in, what to read back --
// follows from those two names, so a node's shape is a consequence of the code
// rather than something the user has to declare twice and keep in step.
package script

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/ludwig/loom/internal/drivers/hostexec"
)

// Lang is a supported scripting language.
type Lang string

const (
	Python Lang = "python"
	JS     Lang = "javascript"
)

// Interpreter reports the binary a language runs on.
func (l Lang) Interpreter() string {
	if l == JS {
		return "node"
	}
	return "python3"
}

// Available reports whether this host can run the language.
func (l Lang) Available() bool { return hostexec.Available(l.Interpreter()) }

func (l Lang) ext() string {
	if l == JS {
		return ".js"
	}
	return ".py"
}

// Port name detection.
//
// Reads of `inp` become inputs and writes to `out` become outputs. Both
// subscript and dotted forms are recognised because each reads naturally in one
// of the two languages, and a user should not have to remember which.
var (
	reInputIndex  = regexp.MustCompile(`\binp\s*\[\s*["']([A-Za-z_][A-Za-z0-9_]*)["']\s*\]`)
	reInputDot    = regexp.MustCompile(`\binp\s*\.\s*([A-Za-z_][A-Za-z0-9_]*)`)
	reInputGet    = regexp.MustCompile(`\binp\s*\.\s*get\s*\(\s*["']([A-Za-z_][A-Za-z0-9_]*)["']`)
	reOutputIndex = regexp.MustCompile(`\bout\s*\[\s*["']([A-Za-z_][A-Za-z0-9_]*)["']\s*\]\s*=`)
	reOutputDot   = regexp.MustCompile(`\bout\s*\.\s*([A-Za-z_][A-Za-z0-9_]*)\s*=[^=]`)
)

// Detect finds the input and output names a script uses.
//
// It is a scan rather than a parse: it has to run on every keystroke-sized edit
// and on code that is halfway through being written, where a real parser would
// simply refuse. The cost is that a name inside a string or a comment counts,
// which shows up as a spurious port the user can see and immediately explain --
// far better than a node whose ports vanish because the code does not compile
// yet.
func Detect(source string) (inputs, outputs []string) {
	return collect(source, reInputIndex, reInputDot, reInputGet),
		collect(source, reOutputIndex, reOutputDot)
}

func collect(source string, res ...*regexp.Regexp) []string {
	seen := map[string]bool{}
	var names []string
	for _, re := range res {
		for _, m := range re.FindAllStringSubmatch(source, -1) {
			name := m[1]
			// `get` is the method, not a port; it only appears via reInputDot
			// when the script uses inp.get("x") in Python.
			if name == "get" || seen[name] {
				continue
			}
			seen[name] = true
			names = append(names, name)
		}
	}
	sort.Strings(names) // a stable port order keeps wires from jumping around
	return names
}

// Result is what a script run produced.
type Result struct {
	Outputs map[string]any
	Stdout  string
}

// prologue and epilogue wrap the user's code.
//
// The user's lines are emitted verbatim at top level, never indented into a
// function: indenting Python would break it outright, and it would put every
// line number in a traceback out of step with what the user wrote.
func wrap(l Lang, source string) string {
	if l == JS {
		return `const _fs = require('fs');
const inp = JSON.parse(_fs.readFileSync(process.argv[2], 'utf8'));
const out = {};
` + source + `
_fs.writeFileSync(process.argv[3], JSON.stringify(out));
`
	}
	return `import json as _json, sys as _sys
inp = _json.loads(open(_sys.argv[1]).read())
out = {}
` + source + `
open(_sys.argv[2], 'w').write(_json.dumps(out, default=str))
`
}

// PrologueLines is how many lines precede the user's first line, so an error
// can be reported against the line the user actually wrote.
const PrologueLines = 3

// Run executes a script with the given inputs and returns its outputs.
func Run(ctx context.Context, l Lang, source string, inputs map[string]any, timeout time.Duration) (Result, error) {
	var res Result

	if !l.Available() {
		return res, fmt.Errorf("%s is not installed on this host", l.Interpreter())
	}

	dir, err := os.MkdirTemp("", "loom-script-")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(dir)

	srcPath := filepath.Join(dir, "script"+l.ext())
	inPath := filepath.Join(dir, "in.json")
	outPath := filepath.Join(dir, "out.json")

	if err := os.WriteFile(srcPath, []byte(wrap(l, source)), 0o600); err != nil {
		return res, err
	}
	inJSON, err := json.Marshal(inputs)
	if err != nil {
		return res, err
	}
	if err := os.WriteFile(inPath, inJSON, 0o600); err != nil {
		return res, err
	}
	// The interpreter writes this; creating it up front means a script that
	// dies before the epilogue produces an empty result rather than a confusing
	// "no such file" on top of the real error.
	if err := os.WriteFile(outPath, []byte("{}"), 0o600); err != nil {
		return res, err
	}

	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	stdout, runErr := hostexec.RunTimeout(ctx, timeout, l.Interpreter(), srcPath, inPath, outPath)
	res.Stdout = stdout
	if runErr != nil {
		return res, adjustLines(l, runErr)
	}

	raw, err := os.ReadFile(outPath)
	if err != nil {
		return res, err
	}
	if err := json.Unmarshal(raw, &res.Outputs); err != nil {
		return res, fmt.Errorf("script produced output that is not JSON: %w", err)
	}
	return res, nil
}

var (
	reLineNo   = regexp.MustCompile(`line (\d+)`)
	reTempPath = regexp.MustCompile(`\s*File "[^"]*"[,]?`)
)

// scriptError turns an interpreter failure into something that names the
// problem.
//
// The default first-line summary is useless here: a Python traceback opens with
// "Traceback (most recent call last):" and puts the actual exception at the
// end. So the full stderr is taken and its tail kept, with line numbers shifted
// back onto the user's own source.
func adjustLines(l Lang, err error) error {
	msg := err.Error()

	var ce *hostexec.CommandError
	if errors.As(err, &ce) && strings.TrimSpace(ce.Stderr) != "" {
		msg = ce.Stderr
	}

	msg = reLineNo.ReplaceAllStringFunc(msg, func(m string) string {
		var n int
		if _, e := fmt.Sscanf(m, "line %d", &n); e != nil {
			return m
		}
		if n <= PrologueLines {
			return m // genuinely inside the wrapper, leave it alone
		}
		return fmt.Sprintf("line %d", n-PrologueLines)
	})

	// The wrapped file lives in a temp directory that is gone by the time the
	// user reads this, so its path is noise around the part that matters.
	msg = reTempPath.ReplaceAllString(msg, "")

	// Keep the tail: for a traceback that is the exception and the frame it
	// came from, which is what the user needs to fix their code.
	lines := []string{}
	for _, l := range strings.Split(msg, "\n") {
		if s := strings.TrimSpace(l); s != "" && s != "Traceback (most recent call last):" {
			lines = append(lines, s)
		}
	}
	if len(lines) == 0 {
		return err
	}
	if len(lines) > 4 {
		lines = lines[len(lines)-4:]
	}
	return fmt.Errorf("%s", strings.Join(lines, " · "))
}
