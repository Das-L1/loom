// Package modbus reads and writes Modbus TCP registers.
//
// Unlike the other drivers there is nothing to detect: Modbus speaks plain TCP
// to whichever device address the user supplies, so the nodes are always
// available and the connection is made per operation.
package modbus

import (
	"context"
	"encoding/binary"
	"fmt"
	"time"

	mb "github.com/goburrow/modbus"
)

// DefaultTimeout bounds a single transaction. Industrial devices are often slow
// but never silent for long, so a short timeout surfaces wiring mistakes fast.
const DefaultTimeout = 5 * time.Second

func withClient(ctx context.Context, addr string, slaveID byte, fn func(mb.Client) error) error {
	h := mb.NewTCPClientHandler(addr)
	h.Timeout = DefaultTimeout
	h.SlaveId = slaveID

	if err := h.Connect(); err != nil {
		return fmt.Errorf("connecting to %s: %w", addr, err)
	}
	defer h.Close()

	done := make(chan error, 1)
	go func() { done <- fn(mb.NewClient(h)) }()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		// Closing the handler unblocks the in-flight read so the goroutine
		// does not outlive the cancelled run.
		h.Close()
		return ctx.Err()
	}
}

// ReadHolding reads count holding registers starting at address.
func ReadHolding(ctx context.Context, addr string, slaveID byte, start, count uint16) ([]uint16, error) {
	var out []uint16
	err := withClient(ctx, addr, slaveID, func(c mb.Client) error {
		b, err := c.ReadHoldingRegisters(start, count)
		if err != nil {
			return err
		}
		out = toWords(b)
		return nil
	})
	return out, err
}

// ReadInput reads count input registers starting at address.
func ReadInput(ctx context.Context, addr string, slaveID byte, start, count uint16) ([]uint16, error) {
	var out []uint16
	err := withClient(ctx, addr, slaveID, func(c mb.Client) error {
		b, err := c.ReadInputRegisters(start, count)
		if err != nil {
			return err
		}
		out = toWords(b)
		return nil
	})
	return out, err
}

// ReadCoils reads count coils starting at address.
func ReadCoils(ctx context.Context, addr string, slaveID byte, start, count uint16) ([]bool, error) {
	var out []bool
	err := withClient(ctx, addr, slaveID, func(c mb.Client) error {
		b, err := c.ReadCoils(start, count)
		if err != nil {
			return err
		}
		// Coils come back bit-packed, least significant bit first.
		out = make([]bool, count)
		for i := range out {
			if i/8 < len(b) {
				out[i] = b[i/8]&(1<<(i%8)) != 0
			}
		}
		return nil
	})
	return out, err
}

// WriteRegister writes one holding register.
func WriteRegister(ctx context.Context, addr string, slaveID byte, register, value uint16) error {
	return withClient(ctx, addr, slaveID, func(c mb.Client) error {
		_, err := c.WriteSingleRegister(register, value)
		return err
	})
}

// WriteCoil writes one coil, which is how most power states are switched.
func WriteCoil(ctx context.Context, addr string, slaveID byte, coil uint16, on bool) error {
	return withClient(ctx, addr, slaveID, func(c mb.Client) error {
		v := uint16(0x0000)
		if on {
			v = 0xFF00 // the protocol's magic value for "on"
		}
		_, err := c.WriteSingleCoil(coil, v)
		return err
	})
}

func toWords(b []byte) []uint16 {
	out := make([]uint16, len(b)/2)
	for i := range out {
		out[i] = binary.BigEndian.Uint16(b[i*2:])
	}
	return out
}
