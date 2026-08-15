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

	"github.com/Das-L1/loom/internal/drivers/mqtt"
	"github.com/Das-L1/loom/internal/engine"
	"github.com/Das-L1/loom/internal/graph"
	"github.com/Das-L1/loom/internal/nodes/trigger"
	"github.com/Das-L1/loom/internal/probe"
	"github.com/Das-L1/loom/internal/registry"
)

const queueDepth = 32

type queuedRun struct {
	b    *bound
	seed map[string]any
}

type runQueue struct {
	mu      sync.Mutex
	pending []queuedRun
	busy    bool
}

type bound struct {
	file string
	ws   *graph.Workspace
	node *graph.Node
	def  *registry.NodeDef

	runner *engine.Runner
	queue  *runQueue
	next   time.Time
	seen   time.Time
}

func (b *bound) name() string {
	title := b.node.Title
	if title == "" {
		title = b.def.Name
	}
	return fmt.Sprintf("%s/%s/%s", filepath.Base(b.file), b.ws.Title, title)
}

type server struct {
	mu       sync.Mutex
	bounds   []*bound
	audit    *engine.Audit
	info     *probe.Info
	inflight int
	logger   *log.Logger
	runCount int
}

func serve(ctx context.Context, dir, listen string, once bool) error {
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

func (s *server) tickLoop(ctx context.Context, once bool) {
	t := time.NewTicker(time.Second)
	defer t.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			fired := s.checkDue(ctx, now)
			if once && fired {
				s.waitIdle(2 * time.Minute)
				s.logger.Printf("fired once, exiting")
				return
			}
		}
	}
}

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

func (s *server) fire(ctx context.Context, b *bound, seed map[string]any) {
	q := b.queue

	q.mu.Lock()
	if len(q.pending) >= queueDepth {
		q.mu.Unlock()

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

func (s *server) runOne(ctx context.Context, b *bound, seed map[string]any) {
	s.logger.Printf("%s: firing", b.name())

	if _, err := b.runner.StartWith(ctx, b.node.ID, seed); err != nil {
		s.logger.Printf("%s: %v", b.name(), err)
		return
	}

	for b.runner.Running() {
		select {
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
			return
		}
	}

	time.Sleep(100 * time.Millisecond)
}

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
