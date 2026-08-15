package registry

import (
	"context"
	"fmt"
	"sort"
	"sync"
)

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

type Port struct {
	ID       string
	Name     string
	Desc     string
	Types    []PortType
	Required bool
}

func (p Port) IsAction() bool {
	for _, t := range p.Types {
		if t == TypeAction {
			return true
		}
	}
	return false
}

type OptionKind string

const (
	OptText   OptionKind = "text"
	OptInt    OptionKind = "int"
	OptBool   OptionKind = "bool"
	OptSelect OptionKind = "select"
	OptSecret OptionKind = "secret"

	OptCode OptionKind = "code"

	OptCombo OptionKind = "combo"
)

type Choice struct {
	Value string
	Label string
}

type Option struct {
	ID      string
	Name    string
	Desc    string
	Kind    OptionKind
	Choices []Choice
	Default any

	DynamicChoices func(ctx context.Context) []Choice
}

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

type RunCtx interface {
	Ctx() context.Context

	NodeID() string

	In(portID string) (Value, error)

	Opt(optionID string) Value

	Set(portID string, v any)

	Next(portID string) error

	Var(name string) Value

	SetVar(name string, v any)

	Output(name string, v any)

	Log(format string, args ...any)

	Audit(action string, detail map[string]any)

	Has(c Capability) bool
}

type Reshaper func(opt func(optionID string) Value) (inputs, outputs []Port)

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

	Reshape Reshaper
}

func (d *NodeDef) Input(id string) (Port, bool) {
	for _, p := range d.Inputs {
		if p.ID == id {
			return p, true
		}
	}
	return Port{}, false
}

func (d *NodeDef) Output(id string) (Port, bool) {
	for _, p := range d.Outputs {
		if p.ID == id {
			return p, true
		}
	}
	return Port{}, false
}

func (d *NodeDef) OptionDef(id string) (Option, bool) {
	for _, o := range d.Options {
		if o.ID == id {
			return o, true
		}
	}
	return Option{}, false
}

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

func Register(d *NodeDef) {
	mu.Lock()
	defer mu.Unlock()
	if _, dup := defs[d.Type]; dup {
		panic(fmt.Sprintf("registry: duplicate node type %q", d.Type))
	}
	defs[d.Type] = d
	order = append(order, d.Type)
}

func Get(typ string) (*NodeDef, bool) {
	mu.RLock()
	defer mu.RUnlock()
	d, ok := defs[typ]
	return d, ok
}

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
