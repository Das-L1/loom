package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Das-L1/loom/internal/bundle"
	"github.com/Das-L1/loom/internal/engine"
	"github.com/Das-L1/loom/internal/graph"
	"github.com/Das-L1/loom/internal/probe"
	"github.com/Das-L1/loom/internal/registry"

	_ "github.com/Das-L1/loom/internal/nodes/ai"
	_ "github.com/Das-L1/loom/internal/nodes/core"
	_ "github.com/Das-L1/loom/internal/nodes/docker"
	_ "github.com/Das-L1/loom/internal/nodes/file"
	_ "github.com/Das-L1/loom/internal/nodes/gui"
	_ "github.com/Das-L1/loom/internal/nodes/homeauto"
	_ "github.com/Das-L1/loom/internal/nodes/net"
	_ "github.com/Das-L1/loom/internal/nodes/proxmox"
	_ "github.com/Das-L1/loom/internal/nodes/script"
	_ "github.com/Das-L1/loom/internal/nodes/stdio"
	_ "github.com/Das-L1/loom/internal/nodes/sys"
	_ "github.com/Das-L1/loom/internal/nodes/trigger"
)

const envFile = "/etc/loom/env"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	args := os.Args[1:]
	cmd := ""
	if len(args) > 0 {
		cmd = args[0]
	}

	if err := engine.LoadEnvFile(envFile); err != nil {
		fmt.Fprintf(os.Stderr, "loom: %s: %v\n", envFile, err)
	}

	if payload, perr := bundle.Self(); perr == nil {
		if err := runApp(ctx, payload); err != nil {
			fmt.Fprintln(os.Stderr, "loom:", err)
			os.Exit(1)
		}
		return
	} else if !errors.Is(perr, bundle.ErrNoPayload) {
		fmt.Fprintln(os.Stderr, "loom: could not read this executable:", perr)
	}

	var err error
	switch cmd {
	case "probe":
		err = cmdProbe(ctx, args[1:])
	case "run":
		err = cmdRun(ctx, args[1:])
	case "serve":
		err = cmdServe(ctx, args[1:])
	case "docs":
		err = cmdDocs(ctx, args[1:])
	case "build":
		err = cmdBuild(ctx, args[1:])
	case "validate":
		if len(args) < 2 {
			err = fmt.Errorf("validate needs a graph file")
		} else {
			err = validateGraph(ctx, args[1])
		}
	case "help", "-h", "--help":
		usage()
	default:
		err = cmdEdit(ctx, args)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "loom:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `loom - a terminal node editor for homelab infrastructure

usage:
  loom [file]              open the editor on a graph (default graph.loom.json)
  loom run [flags] <file>  execute a graph without the editor
  loom serve [flags]       run graphs unattended, honouring their triggers
  loom validate <file>     check a graph without running it
  loom build <file>        compile a panel into a standalone executable
  loom docs [-o file]      write a reference for every node
  loom probe [-choices]    print the capabilities detected on this host
  loom help

build flags:
  -o <name>    where to write the executable (default: the graph's name)

run flags:
  -node <id>   start from a specific node instead of the graph's trigger
  -json        print the run's results as JSON on stdout, progress on stderr
`)
}

func cmdProbe(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("probe", flag.ExitOnError)
	choices := fs.Bool("choices", false, "also resolve every dropdown against this host")
	if err := fs.Parse(args); err != nil {
		return err
	}

	info := probe.Scan(ctx)
	probe.SetCurrent(info)
	fmt.Print(probe.Report(info))

	if *choices {
		fmt.Print(reportChoices(ctx))
	}
	return nil
}

func reportChoices(ctx context.Context) string {
	var b strings.Builder
	b.WriteString("\ndropdowns\n")

	found := false
	for _, def := range registry.All() {
		for _, o := range def.Options {
			if o.DynamicChoices == nil {
				continue
			}
			found = true

			lookup, cancel := context.WithTimeout(ctx, 10*time.Second)
			list := o.DynamicChoices(lookup)
			cancel()

			fmt.Fprintf(&b, "  %-24s %-12s ", def.Type, o.ID)
			if len(list) == 0 {
				b.WriteString("(nothing found)\n")
				continue
			}
			fmt.Fprintf(&b, "%d entries\n", len(list))
			for i, c := range list {
				if i == 6 {
					fmt.Fprintf(&b, "      … and %d more\n", len(list)-i)
					break
				}
				fmt.Fprintf(&b, "      %s\n", c.Label)
			}
		}
	}
	if !found {
		b.WriteString("  none registered\n")
	}
	return b.String()
}

func cmdRun(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	node := fs.String("node", "", "node id to start from")
	asJSON := fs.Bool("json", false, "print results as JSON on stdout")
	rest, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(rest) < 1 {
		return fmt.Errorf("run needs a graph file")
	}
	return runGraph(ctx, rest[0], *node, *asJSON)
}

func cmdServe(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	dir := fs.String("dir", "/etc/loom/graphs", "directory of graphs to watch")
	listen := fs.String("listen", ":7777", "address for webhook triggers; empty disables HTTP")
	once := fs.Bool("once", false, "exit after the first trigger fires, for testing")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return serve(ctx, *dir, *listen, *once)
}

func cmdDocs(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("docs", flag.ExitOnError)
	out := fs.String("o", "docs/NODES.md", "where to write the reference; - for stdout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return writeDocs(ctx, *out)
}

func cmdBuild(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	out := fs.String("o", "", "where to write the executable")
	rest, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(rest) < 1 {
		return fmt.Errorf("build needs a graph file")
	}
	return buildApp(ctx, rest[0], *out)
}

func parseFlags(fs *flag.FlagSet, args []string) ([]string, error) {
	var operands []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			break
		}
		operands = append(operands, fs.Arg(0))
		args = fs.Args()[1:]
	}
	return operands, nil
}

func cmdEdit(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("loom", flag.ExitOnError)
	fs.Usage = usage
	if err := fs.Parse(args); err != nil {
		return err
	}

	path := "graph.loom.json"
	if fs.NArg() > 0 {
		path = fs.Arg(0)
	}
	return runEditor(ctx, path)
}

func openGraph(path string) (*graph.Document, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	return graph.Load(path)
}
