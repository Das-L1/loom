// Package mqtt publishes to and subscribes from an MQTT broker.
//
// Connections are made per operation rather than held open. A node graph runs
// in bursts and may sit idle for hours between runs; a persistent connection
// would have to be reconnected and re-subscribed anyway, and a short-lived one
// keeps the failure entirely inside the node that caused it.
package mqtt

import (
	"context"
	"fmt"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"

	"github.com/Das-L1/loom/internal/probe"
)

// Message is one received publication.
type Message struct {
	Topic   string
	Payload string
}

// Map converts a message to the object shape data wires carry.
func (m Message) Map() map[string]any {
	return map[string]any{"topic": m.Topic, "payload": m.Payload}
}

// Address returns the broker to use: the node's own setting when given,
// otherwise whichever broker the probe found.
func Address(override string) (string, error) {
	if override != "" {
		return override, nil
	}
	info := probe.Current()
	if !info.MQTT.Present {
		return "", fmt.Errorf("no MQTT broker detected on this host")
	}
	return info.MQTT.Addr, nil
}

func connect(ctx context.Context, addr, username, password string) (paho.Client, error) {
	opts := paho.NewClientOptions().
		AddBroker("tcp://" + addr).
		SetClientID(fmt.Sprintf("loom-%d", time.Now().UnixNano())).
		SetConnectTimeout(10 * time.Second).
		SetAutoReconnect(false)
	if username != "" {
		opts.SetUsername(username)
		opts.SetPassword(password)
	}

	c := paho.NewClient(opts)
	tok := c.Connect()
	if !waitCtx(ctx, tok, 10*time.Second) {
		return nil, fmt.Errorf("connecting to %s: %w", addr, tokErr(tok))
	}
	return c, nil
}

// Publish sends one message.
func Publish(ctx context.Context, addr, topic, payload string, qos byte, retain bool, username, password string) error {
	c, err := connect(ctx, addr, username, password)
	if err != nil {
		return err
	}
	defer c.Disconnect(250)

	tok := c.Publish(topic, qos, retain, payload)
	if !waitCtx(ctx, tok, 10*time.Second) {
		return fmt.Errorf("publishing to %s: %w", topic, tokErr(tok))
	}
	return nil
}

// Collect subscribes to a topic and gathers messages until the limit is
// reached or the window elapses.
//
// A graph node has to finish, so subscription is bounded rather than endless:
// the node states plainly how long it will listen and returns what arrived.
func Collect(ctx context.Context, addr, topic string, qos byte, limit int, window time.Duration, username, password string) ([]Message, error) {
	c, err := connect(ctx, addr, username, password)
	if err != nil {
		return nil, err
	}
	defer c.Disconnect(250)

	msgs := make(chan Message, 256)
	tok := c.Subscribe(topic, qos, func(_ paho.Client, m paho.Message) {
		select {
		case msgs <- Message{Topic: m.Topic(), Payload: string(m.Payload())}:
		default: // a slow graph must not stall the broker's callback
		}
	})
	if !waitCtx(ctx, tok, 10*time.Second) {
		return nil, fmt.Errorf("subscribing to %s: %w", topic, tokErr(tok))
	}
	defer c.Unsubscribe(topic)

	deadline := time.After(window)
	var out []Message
	for {
		select {
		case m := <-msgs:
			out = append(out, m)
			if limit > 0 && len(out) >= limit {
				return out, nil
			}
		case <-deadline:
			return out, nil
		case <-ctx.Done():
			return out, ctx.Err()
		}
	}
}

// Listen subscribes and delivers messages to a handler until the context ends.
//
// Collect exists for a node, which must finish; this exists for the daemon,
// which must not. Keeping them separate means neither has to pretend to be the
// other, and the node keeps its bounded, explainable behaviour.
func Listen(ctx context.Context, addr, topic, username, password string, handle func(Message)) error {
	c, err := connect(ctx, addr, username, password)
	if err != nil {
		return err
	}
	defer c.Disconnect(250)

	tok := c.Subscribe(topic, 0, func(_ paho.Client, m paho.Message) {
		handle(Message{Topic: m.Topic(), Payload: string(m.Payload())})
	})
	if !waitCtx(ctx, tok, 10*time.Second) {
		return fmt.Errorf("subscribing to %s: %w", topic, tokErr(tok))
	}

	<-ctx.Done()
	c.Unsubscribe(topic)
	return ctx.Err()
}

// waitCtx waits for a paho token while staying responsive to cancellation.
func waitCtx(ctx context.Context, tok paho.Token, timeout time.Duration) bool {
	select {
	case <-tok.Done():
		return tok.Error() == nil
	case <-time.After(timeout):
		return false
	case <-ctx.Done():
		return false
	}
}

func tokErr(tok paho.Token) error {
	if err := tok.Error(); err != nil {
		return err
	}
	return fmt.Errorf("timed out")
}
