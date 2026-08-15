// Package homeauto registers nodes for MQTT, Home Assistant, ESP32 telemetry
// and Modbus.
package homeauto

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	ha "github.com/Das-L1/loom/internal/drivers/homeassistant"
	"github.com/Das-L1/loom/internal/drivers/modbus"
	"github.com/Das-L1/loom/internal/drivers/mqtt"
	"github.com/Das-L1/loom/internal/registry"
)

func action(id, name, desc string) registry.Port {
	return registry.Port{ID: id, Name: name, Desc: desc, Types: []registry.PortType{registry.TypeAction}}
}

// entityChoices lists the entities Home Assistant currently knows about.
func entityChoices(ctx context.Context) []registry.Choice {
	c, err := ha.New("", "")
	if err != nil {
		return nil
	}
	states, err := c.States(ctx)
	if err != nil {
		return nil
	}
	sort.Slice(states, func(i, j int) bool { return states[i].EntityID < states[j].EntityID })

	out := make([]registry.Choice, 0, len(states))
	for _, st := range states {
		label := st.EntityID
		if name, ok := st.Attributes["friendly_name"].(string); ok && name != "" {
			label = name + " · " + st.EntityID
		}
		out = append(out, registry.Choice{Value: st.EntityID, Label: label})
	}
	return out
}

// entityOption is the picker the entity-addressing nodes share.
func entityOption() registry.Option {
	return registry.Option{
		ID: "entity", Name: "Entity", Kind: registry.OptCombo, Default: "",
		DynamicChoices: entityChoices,
	}
}

func brokerOptions() []registry.Option {
	return []registry.Option{
		{ID: "broker", Name: "Broker", Kind: registry.OptText, Default: "",
			Desc: "host:port. Empty uses the broker found on this host."},
		{ID: "username", Name: "Username", Kind: registry.OptText, Default: ""},
		{ID: "password", Name: "Password", Kind: registry.OptSecret, Default: ""},
	}
}

func init() {
	registry.Register(&registry.NodeDef{
		Type:     "mqtt.publish",
		Name:     "MQTT Publish",
		Category: "Home Automation",
		Desc:     "Publishes a message to a topic.",
		Requires: []registry.Capability{registry.CapMQTT},
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "topic", Name: "Topic", Types: []registry.PortType{registry.TypeText}},
			{ID: "payload", Name: "Payload", Types: []registry.PortType{registry.TypeAny}},
		},
		Options: append(brokerOptions(),
			registry.Option{ID: "topic", Name: "Topic", Kind: registry.OptText, Default: ""},
			registry.Option{ID: "payload", Name: "Payload", Kind: registry.OptText, Default: ""},
			registry.Option{ID: "qos", Name: "QoS", Kind: registry.OptSelect, Default: "0",
				Choices: []registry.Choice{
					{Value: "0", Label: "0 - at most once"},
					{Value: "1", Label: "1 - at least once"},
					{Value: "2", Label: "2 - exactly once"},
				}},
			registry.Option{ID: "retain", Name: "Retain", Kind: registry.OptBool, Default: false}),
		Outputs: []registry.Port{action("action", "Action", "Continues.")},
		Run: func(rc registry.RunCtx) error {
			addr, err := mqtt.Address(rc.Opt("broker").String())
			if err != nil {
				return err
			}
			topic := pick(rc, "topic")
			if topic == "" {
				return fmt.Errorf("no topic given")
			}
			payload := pick(rc, "payload")

			rc.Audit("mqtt-publish", map[string]any{"broker": addr, "topic": topic, "payload": payload})
			err = mqtt.Publish(rc.Ctx(), addr, topic, payload,
				byte(rc.Opt("qos").Int()), rc.Opt("retain").Bool(),
				rc.Opt("username").String(), rc.Opt("password").String())
			if err != nil {
				return err
			}
			rc.Log("published to %s", topic)
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "mqtt.collect",
		Name:     "MQTT Listen",
		Category: "Home Automation",
		Desc:     "Listens on a topic for a bounded window and collects messages.",
		Requires: []registry.Capability{registry.CapMQTT},
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "topic", Name: "Topic", Types: []registry.PortType{registry.TypeText}},
		},
		Options: append(brokerOptions(),
			registry.Option{ID: "topic", Name: "Topic", Kind: registry.OptText, Default: "#"},
			registry.Option{ID: "seconds", Name: "Listen Seconds", Kind: registry.OptInt, Default: 5},
			registry.Option{ID: "limit", Name: "Stop After N", Kind: registry.OptInt, Default: 1,
				Desc: "0 listens for the whole window."}),
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "messages", Name: "Messages", Types: []registry.PortType{registry.TypeList}},
			{ID: "first", Name: "First Payload", Types: []registry.PortType{registry.TypeText}},
			{ID: "count", Name: "Count", Types: []registry.PortType{registry.TypeNumber}},
		},
		Run: func(rc registry.RunCtx) error {
			addr, err := mqtt.Address(rc.Opt("broker").String())
			if err != nil {
				return err
			}
			topic := pick(rc, "topic")
			if topic == "" {
				topic = "#"
			}
			window := time.Duration(rc.Opt("seconds").Int()) * time.Second
			if window <= 0 {
				window = 5 * time.Second
			}

			msgs, err := mqtt.Collect(rc.Ctx(), addr, topic, 0,
				int(rc.Opt("limit").Int()), window,
				rc.Opt("username").String(), rc.Opt("password").String())
			if err != nil {
				return err
			}

			out := make([]any, len(msgs))
			for i, m := range msgs {
				out[i] = m.Map()
			}
			rc.Set("messages", out)
			rc.Set("count", len(out))
			if len(msgs) > 0 {
				rc.Set("first", msgs[0].Payload)
			}
			rc.Log("collected %d message(s) on %s", len(msgs), topic)
			return rc.Next("action")
		},
	})

	// ESP32 boards almost always publish a JSON document on one topic rather
	// than a value per topic, so telemetry routing needs the decode step built
	// in; wiring a separate JSON node in front of every sensor would double the
	// size of a typical graph.
	registry.Register(&registry.NodeDef{
		Type:     "mqtt.telemetry",
		Name:     "ESP32 Telemetry",
		Category: "Home Automation",
		Desc:     "Waits for a JSON telemetry message and decodes it into fields.",
		Requires: []registry.Capability{registry.CapMQTT},
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "topic", Name: "Topic", Types: []registry.PortType{registry.TypeText}},
		},
		Options: append(brokerOptions(),
			registry.Option{ID: "topic", Name: "Topic", Kind: registry.OptText, Default: "esp32/+/telemetry"},
			registry.Option{ID: "seconds", Name: "Wait Seconds", Kind: registry.OptInt, Default: 15},
			registry.Option{ID: "field", Name: "Field", Kind: registry.OptText, Default: "",
				Desc: "Optional field to extract onto the Value output."}),
		Outputs: []registry.Port{
			action("action", "Action", "Ran when a message arrived."),
			action("timeout", "Timeout", "Ran when nothing arrived in the window."),
			{ID: "data", Name: "Data", Types: []registry.PortType{registry.TypeObject}},
			{ID: "value", Name: "Value", Types: []registry.PortType{registry.TypeAny}},
			{ID: "topic", Name: "Topic", Types: []registry.PortType{registry.TypeText}},
		},
		Run: func(rc registry.RunCtx) error {
			addr, err := mqtt.Address(rc.Opt("broker").String())
			if err != nil {
				return err
			}
			topic := pick(rc, "topic")
			window := time.Duration(rc.Opt("seconds").Int()) * time.Second

			msgs, err := mqtt.Collect(rc.Ctx(), addr, topic, 0, 1, window,
				rc.Opt("username").String(), rc.Opt("password").String())
			if err != nil {
				return err
			}
			if len(msgs) == 0 {
				rc.Log("no telemetry on %s within %s", topic, window)
				return rc.Next("timeout")
			}

			m := msgs[0]
			rc.Set("topic", m.Topic)

			var data map[string]any
			if err := json.Unmarshal([]byte(m.Payload), &data); err != nil {
				// Not every board sends JSON; a bare reading is still useful.
				rc.Set("data", map[string]any{"raw": m.Payload})
				rc.Set("value", m.Payload)
				rc.Log("telemetry on %s: %s", m.Topic, m.Payload)
				return rc.Next("action")
			}

			rc.Set("data", data)
			if f := rc.Opt("field").String(); f != "" {
				rc.Set("value", data[f])
			}
			rc.Log("telemetry on %s: %d field(s)", m.Topic, len(data))
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "ha.state",
		Name:     "Entity State",
		Category: "Home Automation",
		Desc:     "Reads a Home Assistant entity's state.",
		Requires: []registry.Capability{registry.CapHomeAssistant},
		Inputs: []registry.Port{
			{ID: "entity", Name: "Entity", Types: []registry.PortType{registry.TypeText}},
		},
		Options: []registry.Option{
			entityOption(),
			{ID: "base", Name: "Base URL", Kind: registry.OptText, Default: ""},
			{ID: "token", Name: "Token", Kind: registry.OptSecret, Default: "env:HASS_TOKEN"},
		},
		Outputs: []registry.Port{
			{ID: "state", Name: "State", Types: []registry.PortType{registry.TypeText}},
			{ID: "attributes", Name: "Attributes", Types: []registry.PortType{registry.TypeObject}},
			{ID: "number", Name: "As Number", Types: []registry.PortType{registry.TypeNumber}},
		},
		Run: func(rc registry.RunCtx) error {
			c, err := ha.New(rc.Opt("base").String(), rc.Opt("token").String())
			if err != nil {
				return err
			}
			entity := pick(rc, "entity")
			if entity == "" {
				return fmt.Errorf("no entity given")
			}
			s, err := c.State(rc.Ctx(), entity)
			if err != nil {
				return err
			}
			rc.Set("state", s.State)
			rc.Set("attributes", s.Attributes)
			if f, err := strconv.ParseFloat(s.State, 64); err == nil {
				rc.Set("number", f)
			}
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "ha.entities",
		Name:     "List Entities",
		Category: "Home Automation",
		Desc:     "Lists Home Assistant entities and their states, optionally by domain.",
		Requires: []registry.Capability{registry.CapHomeAssistant},
		Options: []registry.Option{
			{ID: "domain", Name: "Domain", Kind: registry.OptText, Default: "",
				Desc: "light, switch, sensor … empty lists everything."},
			{ID: "base", Name: "Base URL", Kind: registry.OptText, Default: ""},
			{ID: "token", Name: "Token", Kind: registry.OptSecret, Default: "env:HASS_TOKEN"},
		},
		Outputs: []registry.Port{
			{ID: "entities", Name: "Entities", Types: []registry.PortType{registry.TypeList}},
			{ID: "count", Name: "Count", Types: []registry.PortType{registry.TypeNumber}},
			{ID: "ids", Name: "Entity IDs", Types: []registry.PortType{registry.TypeList}},
		},
		Run: func(rc registry.RunCtx) error {
			c, err := ha.New(rc.Opt("base").String(), rc.Opt("token").String())
			if err != nil {
				return err
			}
			states, err := c.States(rc.Ctx())
			if err != nil {
				return err
			}

			domain := strings.TrimSpace(rc.Opt("domain").String())
			var list, ids []any
			for _, s := range states {
				if domain != "" && !strings.HasPrefix(s.EntityID, domain+".") {
					continue
				}
				list = append(list, s.Map())
				ids = append(ids, s.EntityID)
			}
			rc.Set("entities", list)
			rc.Set("ids", ids)
			rc.Set("count", len(list))
			return nil
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "ha.service",
		Name:     "Call Service",
		Category: "Home Automation",
		Desc:     "Calls a Home Assistant service, such as switch.turn_on.",
		Requires: []registry.Capability{registry.CapHomeAssistant},
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "entity", Name: "Entity", Types: []registry.PortType{registry.TypeText}},
			{ID: "data", Name: "Extra Data", Types: []registry.PortType{registry.TypeObject}},
		},
		Options: []registry.Option{
			{ID: "service", Name: "Service", Kind: registry.OptText, Default: "switch.turn_on",
				Desc: "domain.service, for example light.turn_on"},
			entityOption(),
			{ID: "base", Name: "Base URL", Kind: registry.OptText, Default: ""},
			{ID: "token", Name: "Token", Kind: registry.OptSecret, Default: "env:HASS_TOKEN"},
		},
		Outputs: []registry.Port{action("action", "Action", "Continues.")},
		Run: func(rc registry.RunCtx) error {
			c, err := ha.New(rc.Opt("base").String(), rc.Opt("token").String())
			if err != nil {
				return err
			}
			svc := rc.Opt("service").String()
			domain, service, ok := strings.Cut(svc, ".")
			if !ok {
				return fmt.Errorf("service %q must be written as domain.service", svc)
			}

			data := map[string]any{}
			if v, err := rc.In("data"); err == nil {
				for k, val := range v.Map() {
					data[k] = val.Raw()
				}
			}
			if entity := pick(rc, "entity"); entity != "" {
				data["entity_id"] = entity
			}

			rc.Audit("ha-service", map[string]any{"service": svc, "data": data})
			if err := c.CallService(rc.Ctx(), domain, service, data); err != nil {
				return err
			}
			rc.Log("called %s", svc)
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "modbus.read",
		Name:     "Modbus Read",
		Category: "Home Automation",
		Desc:     "Reads registers or coils from a Modbus TCP device.",
		Requires: []registry.Capability{registry.CapModbus},
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "address", Name: "Device", Types: []registry.PortType{registry.TypeText}},
		},
		Options: []registry.Option{
			{ID: "address", Name: "Device", Kind: registry.OptText, Default: "",
				Desc: "host:port of the Modbus TCP device, for example 192.168.1.50:502."},
			{ID: "slave", Name: "Unit ID", Kind: registry.OptInt, Default: 1},
			{ID: "kind", Name: "Register Kind", Kind: registry.OptSelect, Default: "holding",
				Choices: []registry.Choice{
					{Value: "holding", Label: "Holding Registers"},
					{Value: "input", Label: "Input Registers"},
					{Value: "coil", Label: "Coils"},
				}},
			{ID: "start", Name: "Start Address", Kind: registry.OptInt, Default: 0},
			{ID: "count", Name: "Count", Kind: registry.OptInt, Default: 1},
		},
		Outputs: []registry.Port{
			action("action", "Action", "Continues."),
			{ID: "values", Name: "Values", Types: []registry.PortType{registry.TypeList}},
			{ID: "first", Name: "First", Types: []registry.PortType{registry.TypeNumber}},
		},
		Run: func(rc registry.RunCtx) error {
			addr := pick(rc, "address")
			if addr == "" {
				return fmt.Errorf("no device address given")
			}
			slave := byte(rc.Opt("slave").Int())
			start := uint16(rc.Opt("start").Int())
			count := uint16(rc.Opt("count").Int())
			if count == 0 {
				count = 1
			}

			var values []any
			switch rc.Opt("kind").String() {
			case "coil":
				bits, err := modbus.ReadCoils(rc.Ctx(), addr, slave, start, count)
				if err != nil {
					return err
				}
				for _, b := range bits {
					values = append(values, b)
				}
			case "input":
				words, err := modbus.ReadInput(rc.Ctx(), addr, slave, start, count)
				if err != nil {
					return err
				}
				for _, w := range words {
					values = append(values, int(w))
				}
			default:
				words, err := modbus.ReadHolding(rc.Ctx(), addr, slave, start, count)
				if err != nil {
					return err
				}
				for _, w := range words {
					values = append(values, int(w))
				}
			}

			rc.Set("values", values)
			if len(values) > 0 {
				rc.Set("first", values[0])
			}
			rc.Log("read %d value(s) from %s", len(values), addr)
			return rc.Next("action")
		},
	})

	registry.Register(&registry.NodeDef{
		Type:     "modbus.write",
		Name:     "Modbus Write",
		Category: "Home Automation",
		Desc:     "Writes a register or switches a coil, for power state control.",
		Requires: []registry.Capability{registry.CapModbus},
		Inputs: []registry.Port{
			action("action", "Action", "Executes this node."),
			{ID: "value", Name: "Value", Types: []registry.PortType{registry.TypeAny}},
		},
		Options: []registry.Option{
			{ID: "address", Name: "Device", Kind: registry.OptText, Default: "",
				Desc: "host:port of the Modbus TCP device, for example 192.168.1.50:502."},
			{ID: "slave", Name: "Unit ID", Kind: registry.OptInt, Default: 1},
			{ID: "kind", Name: "Target", Kind: registry.OptSelect, Default: "coil",
				Choices: []registry.Choice{
					{Value: "coil", Label: "Coil (on/off)"},
					{Value: "holding", Label: "Holding Register"},
				}},
			{ID: "register", Name: "Address", Kind: registry.OptInt, Default: 0},
			{ID: "value", Name: "Value", Kind: registry.OptText, Default: "1"},
		},
		Outputs: []registry.Port{action("action", "Action", "Continues.")},
		Run: func(rc registry.RunCtx) error {
			addr := rc.Opt("address").String()
			slave := byte(rc.Opt("slave").Int())
			reg := uint16(rc.Opt("register").Int())

			val := rc.Opt("value")
			if v, err := rc.In("value"); err == nil && !v.IsNil() {
				val = v
			}

			detail := map[string]any{"device": addr, "register": reg, "value": val.String()}
			if rc.Opt("kind").String() == "coil" {
				rc.Audit("modbus-write-coil", detail)
				if err := modbus.WriteCoil(rc.Ctx(), addr, slave, reg, val.Bool()); err != nil {
					return err
				}
				rc.Log("set coil %d on %s to %v", reg, addr, val.Bool())
			} else {
				rc.Audit("modbus-write-register", detail)
				if err := modbus.WriteRegister(rc.Ctx(), addr, slave, reg, uint16(val.Int())); err != nil {
					return err
				}
				rc.Log("set register %d on %s to %d", reg, addr, val.Int())
			}
			return rc.Next("action")
		},
	})
}

// pick reads a setting from the wired input when present, otherwise from the
// node's own option. Every node in this pack offers both, so that a value can
// be either fixed in the inspector or computed upstream.
func pick(rc registry.RunCtx, id string) string {
	if v, err := rc.In(id); err == nil && strings.TrimSpace(v.String()) != "" {
		return strings.TrimSpace(v.String())
	}
	return strings.TrimSpace(rc.Opt(id).String())
}
