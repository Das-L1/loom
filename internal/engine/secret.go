package engine

import (
	"os"
	"strings"
)

// ResolveSecret turns a secret option's stored value into the real secret.
//
// A graph file is meant to be shareable -- copied between hosts, kept in a
// repository, pasted into a message -- so a token written into it leaks the
// moment the graph travels. Secrets are therefore stored as references and
// resolved at run time:
//
//	env:NAME      the environment variable NAME
//	file:/path    the contents of a file, trimmed
//
// Anything else is taken literally, so an existing graph keeps working; the
// validator flags those so they can be moved out at leisure rather than all at
// once.
func ResolveSecret(v string) string {
	switch {
	case strings.HasPrefix(v, "env:"):
		return os.Getenv(strings.TrimPrefix(v, "env:"))

	case strings.HasPrefix(v, "file:"):
		b, err := os.ReadFile(strings.TrimPrefix(v, "file:"))
		if err != nil {
			// An unreadable secret file resolves to nothing, and the node then
			// fails with whatever its service says about a missing credential.
			// That is a better error than the path, which would end up in logs.
			return ""
		}
		return strings.TrimSpace(string(b))

	default:
		return v
	}
}

// LoadEnvFile reads KEY=value lines into the process environment, for the
// daemon and the headless runner. Missing files are not an error: it is a
// convenience, not a requirement.
func LoadEnvFile(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.Trim(strings.TrimSpace(val), `"'`)
		// Anything already in the environment wins, so a one-off override on
		// the command line is not silently undone by the file.
		if _, exists := os.LookupEnv(key); !exists {
			os.Setenv(key, val)
		}
	}
	return nil
}
