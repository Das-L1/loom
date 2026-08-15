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

	"github.com/Das-L1/loom/internal/drivers/hostexec"
)

type Lang string

const (
	Python Lang = "python"
	JS     Lang = "javascript"
)

func (l Lang) Interpreter() string {
	if l == JS {
		return "node"
	}
	return "python3"
}

func (l Lang) Available() bool { return hostexec.Available(l.Interpreter()) }

func (l Lang) ext() string {
	if l == JS {
		return ".js"
	}
	return ".py"
}

var (
	reInputIndex  = regexp.MustCompile(`\binp\s*\[\s*["']([A-Za-z_][A-Za-z0-9_]*)["']\s*\]`)
	reInputDot    = regexp.MustCompile(`\binp\s*\.\s*([A-Za-z_][A-Za-z0-9_]*)`)
	reInputGet    = regexp.MustCompile(`\binp\s*\.\s*get\s*\(\s*["']([A-Za-z_][A-Za-z0-9_]*)["']`)
	reOutputIndex = regexp.MustCompile(`\bout\s*\[\s*["']([A-Za-z_][A-Za-z0-9_]*)["']\s*\]\s*=`)
	reOutputDot   = regexp.MustCompile(`\bout\s*\.\s*([A-Za-z_][A-Za-z0-9_]*)\s*=[^=]`)
)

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

			if name == "get" || seen[name] {
				continue
			}
			seen[name] = true
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

type Result struct {
	Outputs map[string]any
	Stdout  string
}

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

const PrologueLines = 3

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
			return m
		}
		return fmt.Sprintf("line %d", n-PrologueLines)
	})

	msg = reTempPath.ReplaceAllString(msg, "")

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
