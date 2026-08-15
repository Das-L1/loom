package registry

import (
	"context"
	"fmt"
	"sort"
	"sync"
)

// PortType is the type tag carried by a port.
//
// TypeAction is deliberately part of the same enum as the data types, mirroring
// the reference editor: a node's control flow is expressed as ports you wire up
// exactly like data, which is what makes branching visible on the canvas
// instead of hidden in node configuration.
type PortType string

const (
	TypeAction PortType = "action"
	TypeText   PortType = "text"
	TypeNumber PortType = "number"
	TypeBool   PortType = "bool"
	TypeList   PortType = "list"
	TypeObject PortType = "object"
	TypeAny    PortType = "any"
)

// Accepts reports whether a wire may run from an output of type `out` into an
// input accepting `in`. TypeAny is compatible with every data type, but action
// and data never mix -- that separation is what keeps the execution order
// readable.
func Accepts(in []PortType, out PortType) bool {
	outAction := out == TypeAction
	for _, t := range in {
		if (t == TypeAction) != outAction {
			continue
		}
		if t == out || t == TypeAny || out == TypeAny {
			return true
		}
	}
	return false
}

// Port is one connection point on a node.
type Port struct {
	ID       string
	Name     string
	Desc     string
	Types    []PortType
	Required bool
}

// IsAction reports whether this port carries control flow rather than data.
func (p Port) IsAction() bool {
	for _, t := range p.Types {
		if t == TypeAction {
			return true
		}
	}
	return false
}

// OptionKind selects the inspector widget used to edit an option.
type OptionKind string

const (
	OptText   OptionKind = "text"
	OptInt    OptionKind = "int"
	OptBool   OptionKind = "bool"
	OptSelect OptionKind = "select"
	OptSecret OptionKind = "secret"

	// OptCode holds a multi-line program. A single-line field is no way to
	// write code, so the inspector hands this one to $EDITOR instead.
	OptCode OptionKind = "code"

	// OptCombo is a dropdown that can also be typed into. It exists because
	// the useful lists here are discovered rather than fixed: the models a
	// host has pulled, the guests it runs, the containers it hosts. Picking
	// from what is actually there is the common case, but a graph must still
	// be able to name something that will exist later -- a model not yet
	// pulled, a container not yet created -- so free text stays available.
	OptCombo OptionKind = "combo"
)

// Choice is one entry in a select option.
type Choice struct {
	Value string
	Label string
}

// Option is an inline setting edited in the inspector panel. Options are never
// wired; they are the node's own configuration.
type Option struct {
	ID      string
	Name    string
	Desc    string
	Kind    OptionKind
	Choices []Choice
	Default any

	// DynamicChoices, when set, is consulted for this option's entries instead
	// of Choices. This is how the Ollama node offers the models actually
	// present on the host rather than a hardcoded list.
	//
	// It is called off the UI path with a short timeout and its result cached,
	// because these are live queries: listing containers or models means
	// talking to a daemon, and the inspector must not stall on one.
	DynamicChoices func(ctx context.Context) []Choice
}

// Capability is an environment feature a node depends on. Nodes requiring an
// absent capability stay visible in the palette but are not runnable, so the
// user can see what the host would need rather than wondering why a node is
// missing.
type Capability string

const (
	CapProxmox       Capability = "proxmox"
	CapDocker        Capability = "docker"
	CapMQTT          Capability = "mqtt"
	CapHomeAssistant Capability = "homeassistant"
	CapOllama        Capability = "ollama"
	CapGPU           Capability = "gpu"
	CapModbus        Capability = "modbus"
	CapPython        Capability = "python"
	CapNode          Capability = "node"
	CapGotify        Capability = "gotify"
	CapSystemd       Capability = "systemd"
	CapWhisper       Capability = "whisper"
)

// RunCtx is the API a node body uses at runtime. It mirrors the reference
// editor's block API (GetInputValue / GetOptionValue / RunNextBlock) so that
// its 244 block definitions remain a usable design vocabulary when porting.
//
// It is an interface rather than a struct so that the registry does not have to
// import the engine, and so tests can drive nodes with a stub.
type RunCtx interface {
	// Ctx is the cancellation context for the run.
	Ctx() context.Context

	// NodeID identifies this instance. A GUI widget's state belongs to the
	// node it mirrors rather than to the graph, so a node body needs to know
	// which one it is in order to find it.
	NodeID() string

	// In pulls an input value, evaluating upstream data nodes on demand and
	// memoising the result for the rest of the run.
	In(portID string) (Value, error)

	// Opt reads an inspector option.
	Opt(optionID string) Value

	// Set publishes a data output for downstream nodes to pull.
	Set(portID string, v any)

	// Next hands control to whatever is wired to the given action output.
	Next(portID string) error

	// Var reads a run-scoped variable. Variables are how a value crosses a long
	// action chain without a wire threaded through every node in between.
	Var(name string) Value

	// SetVar writes a run-scoped variable.
	SetVar(name string, v any)

	// Output records a named result of the whole run. Results are shown when a
	// run finishes and printed as JSON by `loom run --json`, which is how a
	// graph becomes something another tool can call.
	Output(name string, v any)

	// Log appends a line to the run log shown in the TUI.
	Log(format string, args ...any)

	// Audit records a mutating operation to the append-only audit trail.
	Audit(action string, detail map[string]any)

	// Has reports whether the host provides a capability.
	Has(c Capability) bool
}

// Reshaper derives an instance's own ports from its option values.
//
// Most node types have fixed ports and leave this nil. A script node cannot:
// its ports are whatever the user's code reads and writes, so they are computed
// from the source and differ between two instances of the same type.
type Reshaper func(opt func(optionID string) Value) (inputs, outputs []Port)

// NodeDef is the static definition of a node type: its ports, its options and
// its behaviour. Instances on the canvas reference it by Type.
type NodeDef struct {
	Type     string
	Name     string
	Category string
	Desc     string
	Requires []Capability
	Inputs   []Port
	Options  []Option
	Outputs  []Port
	Run      func(rc RunCtx) error

	// Reshape, when set, recomputes this instance's ports after its options
	// change. The ports it returns are added to those declared above.
	Reshape Reshaper
}

// Input looks up an input port by id.
func (d *NodeDef) Input(id string) (Port, bool) {
	for _, p := range d.Inputs {
		if p.ID == id {
			return p, true
		}
	}
	return Port{}, false
}

// Output looks up an output port by id.
func (d *NodeDef) Output(id string) (Port, bool) {
	for _, p := range d.Outputs {
		if p.ID == id {
			return p, true
		}
	}
	return Port{}, false
}

// OptionDef looks up an option by id.
func (d *NodeDef) OptionDef(id string) (Option, bool) {
	for _, o := range d.Options {
		if o.ID == id {
			return o, true
		}
	}
	return Option{}, false
}

// IsTrigger reports whether the node starts a run rather than continuing one.
// A node with no action inputs but at least one action output is an entry
// point, which is how event nodes are recognised without a separate flag.
func (d *NodeDef) IsTrigger() bool {
	for _, p := range d.Inputs {
		if p.IsAction() {
			return false
		}
	}
	for _, p := range d.Outputs {
		if p.IsAction() {
			return true
		}
	}
	return false
}

var (
	mu    sync.RWMutex
	defs  = map[string]*NodeDef{}
	order []string
)

// Register adds a node definition. It panics on a duplicate type because that
// is a programming error caught at init time, not a runtime condition.
func Register(d *NodeDef) {
	mu.Lock()
	defer mu.Unlock()
	if _, dup := defs[d.Type]; dup {
		panic(fmt.Sprintf("registry: duplicate node type %q", d.Type))
	}
	defs[d.Type] = d
	order = append(order, d.Type)
}

// Get returns the definition for a node type.
func Get(typ string) (*NodeDef, bool) {
	mu.RLock()
	defer mu.RUnlock()
	d, ok := defs[typ]
	return d, ok
}

// All returns every registered definition, sorted by category then name so the
// palette has a stable order across runs.
func All() []*NodeDef {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]*NodeDef, 0, len(defs))
	for _, t := range order {
		out = append(out, defs[t])
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Category != out[j].Category {
			return out[i].Category < out[j].Category
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Categories returns the distinct categories in palette order.
func Categories() []string {
	seen := map[string]bool{}
	var out []string
	for _, d := range All() {
		if !seen[d.Category] {
			seen[d.Category] = true
			out = append(out, d.Category)
		}
	}
	return out
}
