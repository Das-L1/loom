package modbus

import (
	"context"
	"encoding/binary"
	"fmt"
	"time"

	mb "github.com/goburrow/modbus"
)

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

		h.Close()
		return ctx.Err()
	}
}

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

func ReadCoils(ctx context.Context, addr string, slaveID byte, start, count uint16) ([]bool, error) {
	var out []bool
	err := withClient(ctx, addr, slaveID, func(c mb.Client) error {
		b, err := c.ReadCoils(start, count)
		if err != nil {
			return err
		}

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

func WriteRegister(ctx context.Context, addr string, slaveID byte, register, value uint16) error {
	return withClient(ctx, addr, slaveID, func(c mb.Client) error {
		_, err := c.WriteSingleRegister(register, value)
		return err
	})
}

func WriteCoil(ctx context.Context, addr string, slaveID byte, coil uint16, on bool) error {
	return withClient(ctx, addr, slaveID, func(c mb.Client) error {
		v := uint16(0x0000)
		if on {
			v = 0xFF00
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
