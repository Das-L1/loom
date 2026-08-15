package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ludwig/loom/internal/drivers/mqtt"
	"github.com/ludwig/loom/internal/engine"
	"github.com/ludwig/loom/internal/graph"
	"github.com/ludwig/loom/internal/nodes/trigger"
	"github.com/ludwig/loom/internal/probe"
	"github.com/ludwig/loom/internal/registry"
)

// queueDepth bounds how many events may wait on one workspace.
const queueDepth = 32

// queuedRun is an event waiting for its graph to become free.
type queuedRun struct {
	b    *bound
	seed map[string]any
}

// runQueue serialises one workspace's runs. Each workspace has its own, so
// graphs do not block one another.
type runQueue struct {
	mu      sync.Mutex
	pending []queuedRun
	busy    bool
}

// bound is one trigger in one workspace, ready to fire.
type bound struct {
	file string
	ws   *graph.Workspace
	node *graph.Node
	def  *registry.NodeDef

	runner *engine.Runner
	queue  *runQueue // shared with the other triggers of this workspace
	next   time.Time // scheduled triggers only
	seen   time.Time // file triggers: last modification time observed
}

func (b *bound) name() string {
	title := b.node.Title
	if title == "" {
		title = b.def.Name
	}
	return fmt.Sprintf("%s/%s/%s", filepath.Base(b.file), b.ws.Title, title)
}

// server holds everything the daemon is watching.
type server struct {
	mu       sync.Mutex
	bounds   []*bound
	audit    *engine.Audit
	info     *probe.Info
	inflight int // runs queued or under way, across every workspace
	logger   *log.Logger
	runCount int
}

// serve loads a directory of graphs and runs them when their triggers fire.
//
// The editor cannot do this job: it only exists while someone is looking at it,
// and a schedule that stops when you close the window is not automation. The
// daemon reuses the same engine and writes to the same audit trail, so a graph
// behaves identically whether it was started by a keypress or by a timer.
func serve(ctx context.Context, dir, listen string, once bool) error {
	// The env file is loaded in main, for every subcommand.

	// Say so before scanning: it takes a few seconds, and a daemon that prints
	// nothing while it starts looks like a daemon that has hung.
	boot := log.New(os.Stdout, "", log.LstdFlags)
	boot.Printf("scanning host capabilities…")
	info := probe.Scan(ctx)
	probe.SetCurrent(info)
	boot.Printf("scan finished in %s", info.ScanTime.Round(time.Millisecond))

	audit, err := engine.OpenAudit(engine.DefaultAuditPath())
	if err != nil {
		fmt.Fprintln(os.Stderr, "loom: audit trail unavailable:", err)
	}
	defer audit.Close()

	s := &server{
		audit:  audit,
		info:   info,
		logger: log.New(os.Stdout, "", log.LstdFlags),
	}

	if err := s.load(dir); err != nil {
		return err
	}
	if len(s.bounds) == 0 {
		return fmt.Errorf("no trigger nodes found in %s", dir)
	}
	s.logger.Printf("watching %d trigger(s) from %s", len(s.bounds), dir)
	for _, b := range s.bounds {
		s.logger.Printf("  %s  (%s)", b.name(), b.def.Type)
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); s.subscribeMQTT(ctx) }()

	if listen != "" {
		wg.Add(1)
		go func() { defer wg.Done(); s.listenHTTP(ctx, listen) }()
	}

	s.tickLoop(ctx, once)
	cancel()
	wg.Wait()
	return nil
}

// load reads every graph in a directory and binds its triggers.
func (s *server) load(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	now := time.Now()
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		doc, err := graph.Load(path)
		if err != nil {
			s.logger.Printf("skipping %s: %v", e.Name(), err)
			continue
		}

		// Every workspace in the file is a graph in its own right, so tabs are
		// separate automations rather than decoration.
		for _, ws := range doc.Workspaces {
			if problems := engine.Validate(ws, s.info.Caps); engine.HasErrors(problems) {
				s.logger.Printf("skipping %s/%s: %s", e.Name(), ws.Title, problems[0])
				continue
			}
			runner := engine.New(ws, s.info.Caps, s.audit)
			queue := &runQueue{}
			go drainEvents(runner, s.logger, ws)

			for _, n := range ws.Nodes {
				def, ok := registry.Get(n.Type)
				if !ok || !def.IsTrigger() || !strings.HasPrefix(n.Type, "trigger.") {
					continue
				}
				b := &bound{file: path, ws: ws, node: n, def: def, runner: runner, queue: queue}
				if err := s.schedule(b, now); err != nil {
					s.logger.Printf("skipping %s: %v", b.name(), err)
					continue
				}
				s.bounds = append(s.bounds, b)
			}
		}
	}
	return nil
}

// schedule works out when a time-based trigger should next fire.
func (s *server) schedule(b *bound, now time.Time) error {
	switch b.node.Type {
	case "trigger.schedule":
		next, err := trigger.NextFire(
			optString(b, trigger.OptMode, "interval"),
			int(optInt(b, trigger.OptEvery, 300)),
			optString(b, trigger.OptAt, "09:00"),
			now)
		if err != nil {
			return err
		}
		b.next = next

	case "trigger.file":
		b.next = now.Add(time.Duration(optInt(b, trigger.OptEvery, 30)) * time.Second)
		if fi, err := os.Stat(optString(b, trigger.OptPath, "")); err == nil {
			b.seen = fi.ModTime()
		}
	}
	return nil
}

// tickLoop drives the time-based triggers.
func (s *server) tickLoop(ctx context.Context, once bool) {
	// A one-second tick is coarse enough to cost nothing and fine enough that
	// no schedule anyone writes in a TUI will notice the granularity.
	t := time.NewTicker(time.Second)
	defer t.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			fired := s.checkDue(ctx, now)
			if once && fired {
				// -once exists so the daemon can be tested without waiting for
				// a schedule to come round twice. Runs start in the background,
				// so the loop has to wait for the one it just triggered:
				// returning here would cancel the context and kill the very run
				// the flag exists to observe.
				s.waitIdle(2 * time.Minute)
				s.logger.Printf("fired once, exiting")
				return
			}
		}
	}
}

// waitIdle blocks until no run is in flight, or the deadline passes.
func (s *server) waitIdle(limit time.Duration) {
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		busy := s.inflight
		s.mu.Unlock()
		if busy == 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	s.logger.Printf("gave up waiting for the run to finish")
}

func (s *server) checkDue(ctx context.Context, now time.Time) bool {
	s.mu.Lock()
	due := []*bound{}
	for _, b := range s.bounds {
		if b.next.IsZero() || now.Before(b.next) {
			continue
		}
		due = append(due, b)
	}
	s.mu.Unlock()

	fired := false
	for _, b := range due {
		switch b.node.Type {
		case "trigger.schedule":
			s.fire(ctx, b, map[string]any{"firedAt": now.Format(time.RFC3339)})
			fired = true

		case "trigger.file":
			path := optString(b, trigger.OptPath, "")
			fi, err := os.Stat(path)
			if err == nil && fi.ModTime().After(b.seen) {
				b.seen = fi.ModTime()
				body, _ := os.ReadFile(path)
				s.fire(ctx, b, map[string]any{"path": path, "content": string(body)})
				fired = true
			}
		}
		_ = s.schedule(b, now)
	}
	return fired
}

// subscribeMQTT listens on every topic the graphs asked for.
func (s *server) subscribeMQTT(ctx context.Context) {
	for _, b := range s.bounds {
		if b.node.Type != "trigger.mqtt" {
			continue
		}
		b := b
		addr, err := mqtt.Address(optString(b, trigger.OptBroker, ""))
		if err != nil {
			s.logger.Printf("%s: %v", b.name(), err)
			continue
		}
		topic := optString(b, trigger.OptTopic, "#")

		go func() {
			s.logger.Printf("%s: subscribing to %s on %s", b.name(), topic, addr)
			err := mqtt.Listen(ctx, addr, topic,
				optString(b, trigger.OptUsername, ""), optString(b, trigger.OptPassword, ""),
				func(m mqtt.Message) {
					seed := map[string]any{"topic": m.Topic, "payload": m.Payload}
					var decoded any
					if json.Unmarshal([]byte(m.Payload), &decoded) == nil {
						seed["json"] = decoded
					}
					s.fire(ctx, b, seed)
				})
			if err != nil && ctx.Err() == nil {
				s.logger.Printf("%s: subscription ended: %v", b.name(), err)
			}
		}()
	}
	<-ctx.Done()
}

// listenHTTP serves the webhook triggers plus a little status.
func (s *server) listenHTTP(ctx context.Context, addr string) {
	mux := http.NewServeMux()

	for _, b := range s.bounds {
		if b.node.Type != "trigger.webhook" {
			continue
		}
		b := b
		path := optString(b, trigger.OptPath, "")
		if !strings.HasPrefix(path, "/") {
			s.logger.Printf("%s: path %q must start with a slash", b.name(), path)
			continue
		}
		s.logger.Printf("%s: serving %s", b.name(), path)

		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
			seed := map[string]any{
				"body":   string(body),
				"method": r.Method,
			}
			query := map[string]any{}
			for k, v := range r.URL.Query() {
				if len(v) > 0 {
					query[k] = v[0]
				}
			}
			seed["query"] = query
			var decoded any
			if json.Unmarshal(body, &decoded) == nil {
				seed["json"] = decoded
			}

			// Answer immediately and run the graph behind it: a webhook sender
			// should not be held open for however long an automation takes.
			s.fire(ctx, b, seed)
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprintln(w, "accepted")
		})
	}

	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("/graphs", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		out := make([]map[string]any, 0, len(s.bounds))
		for _, b := range s.bounds {
			out = append(out, map[string]any{
				"file": b.file, "workspace": b.ws.Title,
				"trigger": b.def.Type, "name": b.name(),
			})
		}
		json.NewEncoder(w).Encode(map[string]any{"triggers": out, "runs": s.runCount})
	})

	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { <-ctx.Done(); srv.Close() }()

	s.logger.Printf("listening on %s", addr)
	if err := srv.ListenAndServe(); err != nil && ctx.Err() == nil {
		s.logger.Printf("http server stopped: %v", err)
	}
}

// fire starts a run, unless that trigger's previous run is still going.
// fire queues an event for its workspace.
//
// Runs of one workspace are serialised, because they share a Runner and because
// interleaving two graphs' mutations against the same infrastructure would make
// the audit trail far harder to read back than the throughput is worth. But
// serialised is not the same as discarded: an event that arrives while the
// graph is busy waits its turn. Dropping it was a real bug — a webhook would be
// answered "accepted" and then never run.
//
// Different workspaces have different queues and different Runners, so one
// graph sitting in a delay never blocks another.
func (s *server) fire(ctx context.Context, b *bound, seed map[string]any) {
	q := b.queue

	q.mu.Lock()
	if len(q.pending) >= queueDepth {
		q.mu.Unlock()
		// Bounded, and loudly: unbounded queueing turns a runaway topic into
		// memory growth, and silence here is what made the original bug
		// invisible.
		s.logger.Printf("%s: %d already waiting, dropping this event", b.name(), queueDepth)
		return
	}
	q.pending = append(q.pending, queuedRun{b: b, seed: seed})
	waiting := len(q.pending)

	s.mu.Lock()
	s.inflight++
	s.runCount++
	s.mu.Unlock()

	if q.busy {
		q.mu.Unlock()
		s.logger.Printf("%s: queued behind the running graph (%d waiting)", b.name(), waiting)
		return
	}
	q.busy = true
	q.mu.Unlock()

	go s.drain(ctx, q)
}

// drain runs one workspace's queued events, one at a time.
func (s *server) drain(ctx context.Context, q *runQueue) {
	for {
		q.mu.Lock()
		if len(q.pending) == 0 || ctx.Err() != nil {
			q.busy = false
			q.mu.Unlock()
			return
		}
		item := q.pending[0]
		q.pending = q.pending[1:]
		q.mu.Unlock()

		s.runOne(ctx, item.b, item.seed)

		s.mu.Lock()
		s.inflight--
		s.mu.Unlock()
	}
}

// runOne executes a single queued event and waits for it to finish.
func (s *server) runOne(ctx context.Context, b *bound, seed map[string]any) {
	s.logger.Printf("%s: firing", b.name())

	if _, err := b.runner.StartWith(ctx, b.node.ID, seed); err != nil {
		s.logger.Printf("%s: %v", b.name(), err)
		return
	}

	// StartWith returns as soon as the run is under way, so this has to wait
	// for it: otherwise the queue would start the next event immediately and
	// -once would tear the process down before the run it started did anything.
	for b.runner.Running() {
		select {
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
			return
		}
	}
	// Give the event drainer a moment to print what the run reported.
	time.Sleep(100 * time.Millisecond)
}

// drainEvents keeps a runner's channel moving and logs what the graph reports.
// Without a reader the engine blocks on its first message.
func drainEvents(r *engine.Runner, logger *log.Logger, ws *graph.Workspace) {
	for ev := range r.Events() {
		switch e := ev.(type) {
		case engine.LogLine:
			logger.Printf("  %s: %s", nodeLabel(ws, e.Node), e.Text)
		case engine.NodeFinished:
			if e.Err != nil {
				logger.Printf("  %s failed: %v", nodeLabel(ws, e.Node), e.Err)
			}
		case engine.RunFinished:
			if e.Err != nil {
				logger.Printf("run failed after %s: %v", e.Duration.Round(time.Millisecond), e.Err)
				continue
			}
			msg := fmt.Sprintf("run finished in %s", e.Duration.Round(time.Millisecond))
			for k, v := range e.Results {
				msg += fmt.Sprintf("  %s=%v", k, v)
			}
			logger.Print(msg)
		}
	}
}

func nodeLabel(ws *graph.Workspace, id graph.NodeID) string {
	n := ws.Node(id)
	if n == nil {
		return string(id)
	}
	if n.Title != "" {
		return n.Title
	}
	if def, ok := registry.Get(n.Type); ok {
		return def.Name
	}
	return n.Type
}

// Option readers that fall back to the definition's default, and resolve
// secrets the same way a run would.
func optString(b *bound, id, fallback string) string {
	if v, ok := b.node.Options[id]; ok && v != nil {
		s := fmt.Sprint(v)
		if o, ok := b.def.OptionDef(id); ok && o.Kind == registry.OptSecret {
			return engine.ResolveSecret(s)
		}
		if s != "" {
			return s
		}
	}
	if o, ok := b.def.OptionDef(id); ok && o.Default != nil {
		if s := fmt.Sprint(o.Default); s != "" {
			return s
		}
	}
	return fallback
}

func optInt(b *bound, id string, fallback int64) int64 {
	if v, ok := b.node.Options[id]; ok && v != nil {
		switch n := v.(type) {
		case float64:
			return int64(n)
		case int:
			return int64(n)
		case int64:
			return n
		}
	}
	if o, ok := b.def.OptionDef(id); ok {
		switch n := o.Default.(type) {
		case float64:
			return int64(n)
		case int:
			return int64(n)
		}
	}
	return fallback
}
