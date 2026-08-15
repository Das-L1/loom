# Loom

A terminal node editor for infrastructure automation, built with Bubble Tea.

Loom scans the host it runs on, works out what infrastructure is actually there
— Proxmox, a Docker daemon, an MQTT broker, Home Assistant, an Ollama server, a
GPU — and enables the node packs that match. Nodes whose requirements are
missing stay visible but greyed, so the palette shows what the host *could* do,
not only what it can.

Graphs run against the real machine. They can also be compiled into a single
standalone executable, with an optional GUI, that runs anywhere the binary does.

```
loom [file]              open the editor on a graph (default graph.loom.json)
loom run [flags] <file>  execute a graph headlessly, for cron or a timer
loom serve [flags]       run graphs unattended, honouring their triggers
loom build [flags] file  compile a graph into a standalone executable
loom validate <file>     check a graph without running it
loom docs [-o file]      write a reference for every node
loom probe [-choices]    print what this host provides
loom help
```

## Install

Loom is a single static binary with no runtime dependencies.

```console
$ ./install.sh
```

The installer builds from source if Go 1.24 or newer is available, or installs
the binary beside it if you are running from a release archive. It installs to
`/usr/local/bin` when it can write there and `~/.local/bin` otherwise, and tells
you which it chose.

To build by hand:

```console
$ go build -o loom ./cmd/loom
```

Linux, macOS and Windows are supported; the capability probe finds the most on
Linux, since that is where the infrastructure it looks for usually lives.

## Two surfaces

A graph is drawn on the **canvas**: nodes wired by control and data. Press
`ctrl+u` and it also gets a **panel** — a second surface where `gui.*` nodes on
the graph become widgets someone can use.

```
╭ Disk ────────────────────────────────────────────────╮
│ Fullest filesystem                                5% │
│ ███░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░ │
╰──────────────────────────────────────────────────────╯
╭────────────────────────────────╮  ┏━━━━━━━━━━━━━━━━┓
│ Note              weekly check │  ┃   ▸ Refresh    ┃
╰────────────────────────────────╯  ┗━━━━━━━━━━━━━━━━┛
```

Placing `gui.input.slider` on the canvas and wiring its output into your logic
is what makes the widget mean something; the panel is only where you decide
where it sits. `ctrl+e` switches between arranging the panel and using it.

While a run is in flight, a display still waiting for its value shows a spinner
and its caption rather than the previous run's answer, which would otherwise sit
there looking like this one's.

## Compiling a graph

`ctrl+p` in the editor, or `loom build`, writes a standalone executable that
carries the graph inside it:

```console
$ loom build chat.loom.json
built chat (13.2 MB) — a panel with 3 element(s)
```

The result needs nothing installed. It is a copy of the loom binary with the
graph appended past the end of the executable image, which is why building needs
no toolchain on the machine doing it.

A compiled graph has two shapes, chosen by what is on the other end of stdout.
With a terminal there it opens the panel; in a pipeline it runs once and exits:

```console
$ echo "why is the sky blue?" | ./ai-filter
The atmosphere scatters shorter-wavelength blue light more effectively than
other colors due to molecular interactions called Rayleigh scattering.
```

`io.stdin` and `io.stdout` are what make that work. Headless progress goes to
stderr and nothing else touches stdout, so a pipe carries only the answer. A
graph needs no panel to compile — `io.stdin → work → io.stdout` is a perfectly
good program with nothing to show.

## Graphs that run themselves

A trigger node has no action input, so `loom serve` can bind it and start the
graph when something happens:

| Trigger | Fires when |
|---|---|
| `trigger.schedule` | every N seconds, or daily at a time |
| `trigger.mqtt` | a message arrives on a topic |
| `trigger.webhook` | something POSTs to its path |
| `trigger.file` | a file's modification time changes |

The event's data is seeded onto the trigger's output ports before the run walks
the graph, so a payload arrives downstream through the ordinary pull path rather
than a side channel. Every trigger also runs manually with `r` in the editor, so
a graph can be tried before it is left alone.

`deploy/loom.service` runs the daemon under systemd:

```console
$ sudo install -m644 deploy/loom.service /etc/systemd/system/
$ sudo systemctl enable --now loom
```

## The palette shows only what this host can run

A node whose capabilities are missing is left out, and a category with nothing
runnable in it disappears with its entries — the list describes *this* machine.
`ctrl+a` suspends that when the question is what the editor could do elsewhere.

This applies to the palette only. A node already on a canvas is still drawn when
its capability is absent, so a graph written on a better-equipped host stays
openable and legible here.

Because of that, a node's `Requires` is load-bearing: a wrong entry no longer
mislabels a node, it makes it vanish.

## Node reference

`docs/NODES.md` documents all 93 nodes across 14 categories — ports, options,
defaults and what each one needs from the host. It is generated from the
registry, so it cannot drift from the code:

```console
$ loom docs -o docs/NODES.md
wrote docs/NODES.md (93 nodes)
```

## The run log

Each run is bounded by a divider carrying its id at the top and how long it took
at the bottom, so a panel that would otherwise be one long stream reads as a
sequence of runs:

```
── run log ─────────────────────── audit ~/.local/state/loom/audit.jsonl ──
──────────────────────── run-1786-4027 ────────────────────────
 23:20:25  Disk Usage      fullest: / at 43%
 23:20:25  Host Status     host: cpu 0% · mem 2% · load 1.95
 23:20:25  Start Guest     ✗ container refused to start
 23:20:25  health          = disk 42.8% on / · mem 18/756 GiB
────────────────────── finished in 1.169s ──────────────────────
```

Entries are stored structured and laid out in columns at render time, so the
node names line up and the panel re-lays itself when the terminal is resized.
Below 72 columns the clock is dropped — the message is what is being read.
Failures carry a `✗` as well as the colour, so they are findable when scrolling
back and on a terminal with no colour to spare.

## Dropdowns come from the host

Options that name something the host has — a model, a guest, a container, a
storage, an entity — are populated by asking it, not from a hardcoded list:

| Option | Offers |
|---|---|
| `ai.*` model | the models Ollama has pulled |
| `chatgpt.prompt` model | what the signed-in ChatGPT account offers |
| `proxmox.*` guest | every VM and container, with id and status |
| `proxmox.backup` storage | the storages, with how full each is |
| `docker.*` container | what the daemon is hosting, running or not |
| `ha.*` entity | Home Assistant's entities, by friendly name |

`←`/`→` steps through the list; `enter` types a value instead, because a graph
must be able to name a model that has not been pulled yet or a container that
does not exist yet. A stored value the host no longer offers is kept rather than
replaced. Lookups run off the UI thread and are cached for a minute, so arrowing
through a node's fields does not re-query a daemon per keystroke.

`loom probe -choices` resolves every one of them from the command line, which
answers the question an empty dropdown raises: whether the editor failed to ask,
or the host had nothing to give.

## Secrets

An option marked secret holds a *reference*, resolved at run time:

```
env:HASS_TOKEN      the environment variable
file:/etc/loom/tok  the file's contents, trimmed
```

Anything else is taken literally and still works, but validation flags it and
the inspector marks it, because a graph file is meant to be shareable and a
token written into one leaks the moment the graph travels. Every subcommand
reads `/etc/loom/env` first, so host credentials live on the host.

Note that a compiled graph embeds its own JSON in the clear. Secret references
travel; the secrets they name do not.

The ChatGPT node leans on this: its token option defaults to a `file:` reference
into the state directory (`~/.local/state/loom/chatgpt.json`), and the sign-in
writes that file — so the session is a host credential like any other, and the
graphs using it stay shareable. The first sign-in is a device flow: the run log
prints a URL and a code. If the page rejects the code, the account must first
allow device code authorization for Codex under chatgpt.com → Settings →
Security; re-running fetches a fresh code.

## Graphs as callable units

An **Output** node records a named result. Results are shown in a popup when a
run finishes in the editor, and printed as JSON by `loom run -json`, so a graph
can be a step in someone else's automation rather than only something to look
at. Progress goes to stderr under `-json`, so the two can be piped apart:

```console
$ loom run -json examples/script-report.loom.json 2>/dev/null
{
  "durationMs": 1493,
  "ok": true,
  "results": {
    "busiest": "media",
    "idle": "idle: build, staging",
    "summary": "6 of 8 running, 669.0 GiB allocated"
  }
}
```

## Script nodes

Python and JavaScript nodes run code you write, and **their ports come from the
code**. A script receives `inp` and fills `out`; anything it reads off one
becomes an input port and anything it writes to the other becomes an output,
appearing on the node as soon as you save:

```python
guests = inp["guests"]                        # -> an input port named guests
running = [g for g in guests if g["status"] == "running"]
out["summary"] = "%d running" % len(running)  # -> an output port named summary
```

Both subscript and dotted forms are recognised, so `inp.name` and `inp["name"]`
work the same and each language reads naturally. Values cross as JSON, so lists
and objects from the infrastructure nodes arrive as real lists and dicts.

Press `enter` (or `e`) on a node's **Code** field to open it in `$EDITOR`; the
editor takes over the terminal and the ports are recomputed the moment it
closes. A wire pointing at a port your rewrite removed is dropped with it.

Script nodes execute whatever code they contain, with the privileges loom is
running under. That is the point of them, and the same caution applies as to any
script you would run on the host yourself.

## Design

**Zoom is discrete, not continuous.** A terminal cell cannot be subdivided, so
zoom is a small set of levels, each a whole-number divisor of world units per
cell (1, 2, 4, 8). Every camera transform is integer arithmetic: no rounding
drift while panning, and `screen → world → screen` is exactly the identity,
which is what makes mouse hit-testing trustworthy. Legibility becomes a design
property rather than an accident — ports are only addressable at the two closest
levels, and a node collapses to a single glyph at map zoom.

**Control is pushed, data is pulled.** A node hands control onward with
`rc.Next("action")` and asks for values with `rc.In("value")`, which evaluates
upstream data nodes on demand and memoises them for the run. Wiring the two on
one canvas is what lets a graph express "do this, then that" and "this value
comes from there" in one picture.

**The canvas is the only hand-rendered part.** Lip Gloss composes blocks; it
cannot place overlapping content freely, which is exactly what wires passing
under nodes requires. So the canvas rasterises into a cell buffer — wires first
via a direction-mask grid that resolves junctions automatically, then nodes over
them by z-order — and hands Lip Gloss a finished string. Cells are batched into
runs of identical style, which matters far more over SSH than locally.

**Mouse motion is coalesced.** Motion events arrive faster than a remote
terminal can repaint. Drag state updates on every event, but the canvas
re-rasterises at most once per frame interval and the result is cached behind a
pointer (Bubble Tea's `View` has a value receiver, so anything it writes to the
model is discarded). This is the single largest factor in how the editor feels
over SSH.

**A panel is a projection of the layout, not a second program.** The layout is
data in the document; the renderer is a package the editor merely calls. That is
what lets a compiled panel behave identically to the one it was built from.

## Keys

| | |
|---|---|
| `hjkl` / arrows | pan · `+` `-` zoom · `0` fit graph |
| `⇧`+arrows | move the selected node |
| `tab` | cycle focus · `enter` inspect · `a` add · `d` delete · `x` unwire |
| `y` copy · `P` paste | `u` undo · `ctrl+r` redo · `ctrl+g` snap to grid |
| `r` run · `c` cancel · `R` last result · `!` check the graph · `s` save | `p` `i` `o` `g` toggle panels · `ctrl+a` show every node · `]` `n` workspace tabs |
| `ctrl+u` panel on/off · `ctrl+e` arrange or use · `ctrl+p` export | `N` add a note · `?` help · `q` quit |

On the panel: `enter` places from the sidebar, `⇧`+arrows move an element,
`ctrl`+arrows resize it, `d` removes it without touching its node. In use mode,
`tab` focuses a widget, `←`/`→` adjusts it, `enter` presses a button.

Mouse: drag the canvas to pan, a node to move it, a port to wire it. The wheel
zooms the canvas around the pointer, and scrolls the palette when it is over it.

- **shift-drag** on empty canvas draws a rubber band and adds everything it
  touches to the selection; **shift-click** a node toggles it.
- **click a wire** to select it, then `d` to delete just that connection.

## Environment

Colour handling is settled before the first frame, so a terminal that never
answers a background-colour query cannot stall startup:

- `LOOM_THEME=dark|light`
- `LOOM_COLOR=none|16|256|truecolor`, `NO_COLOR=1`

With none set, detection behaves normally.

## Execution is live

Running a graph performs real operations against real infrastructure. A node
that stops a container stops it. There is no dry-run mode.

Every mutating call is appended to `~/.local/state/loom/audit.jsonl` with a
timestamp, the node that issued it, the resolved command and its result, so the
record outlives the session that produced it. `!` checks a graph without running
it, and `r` runs that check first rather than starting a run that would fail
several nodes in.

## Layout

```
cmd/loom/              entry, subcommands, compiled-panel bootstrap
internal/graph/        document model and workspace codec
internal/registry/     node definitions, port types, capability gating
internal/engine/       executor, run cache, audit trail
internal/canvas/       camera, cell buffer, wire router, spatial index
internal/tui/          Model, Update, View, panels
internal/gui/          panel layout renderer and widget state
internal/bundle/       compiling a graph into a standalone executable
internal/probe/        environment detection
internal/drivers/      proxmox, docker, mqtt, homeassistant, modbus, ollama, chatgpt
internal/nodes/        the node packs registered against those drivers
examples/              runnable graphs
```

## Examples

Three of these run anywhere; the rest want infrastructure to talk to.

- `examples/disk-panel.loom.json` — runs anywhere. A gauge, a text field and a
  button, reading the local filesystems.
- `examples/webhook-notify.loom.json` — runs anywhere. POST to
  `:7777/hooks/notify` and the graph runs with the body on its input.
- `examples/ai-chat.loom.json` — a chat panel: a prompt field, a Send button and
  a response box that animates while the model thinks. Needs Ollama.
- `examples/ai-filter.loom.json` — the same idea with no panel at all, as a Unix
  filter. Needs Ollama.
- `examples/chatgpt-chat.loom.json` — the chat panel talking to ChatGPT instead
  of a local model. No API key: the first run prints a URL and a code to sign
  in with your own account, and the session is then reused.
- `examples/homelab-report.loom.json` — read-only: lists containers, filters the
  stopped ones, names them. Needs Proxmox.
- `examples/snapshot-cycle.loom.json` — mutating: starts a stopped container,
  snapshots it, stops it, removes the snapshot, leaving the host exactly as it
  was found. Needs Proxmox.
- `examples/script-report.loom.json` — Proxmox data into a Python node, its
  result into a JavaScript node, both into Output nodes returned by `-json`.
- `examples/host-health.loom.json` — Host Status and Guest Info into a Template
  node, whose input ports are the `{placeholders}` in its text. Needs Proxmox.
- `examples/watchdog.loom.json` — a schedule trigger checking disk and host
  health on an interval, for `loom serve`. Needs Proxmox.
- `examples/mqtt-alert.loom.json` — anything on `loom/alert` becomes a Gotify
  push, with the token stored as a reference rather than in the file.
- `examples/housekeeping.loom.json` — time and disk into a line appended to a
  log, the logs counted, a gateway pinged, the broker's memory read.

## Licence

MIT — see `LICENSE`. Use it, change it, redistribute it; keep the copyright
notice.
