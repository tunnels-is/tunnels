package client

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun"
)

type captureTUN struct {
	mu     sync.Mutex
	writes int
	pkts   int
}

// File ...
func (c *captureTUN) File() *os.File { return nil }

// MTU ...
func (c *captureTUN) MTU() (int, error) { return 1420, nil }

// Name ...
func (c *captureTUN) Name() (string, error) { return "cap", nil }

// Events ...
func (c *captureTUN) Events() <-chan tun.Event { return nil }

// Read ...
func (c *captureTUN) Read([][]byte, []int, int) (int, error) {
	return 0, nil
}

// Close ...
func (c *captureTUN) Close() error { return nil }

// BatchSize ...
func (c *captureTUN) BatchSize() int { return 128 }

// Write ...
func (c *captureTUN) Write(bufs [][]byte, _ int) (int, error) {
	c.mu.Lock()
	c.writes++
	c.pkts += len(bufs)
	c.mu.Unlock()
	return len(bufs), nil
}

func (c *captureTUN) snapshot() (writes, pkts int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.writes, c.pkts
}

func tcpIngressBuf(offset int) []byte {
	buf := make([]byte, offset+40)
	buf[offset] = 0x45
	binary.BigEndian.PutUint16(buf[offset+2:], 40)
	buf[offset+9] = 6
	return buf
}

type headroomTUN struct {
	captureTUN
	mu      sync.Mutex
	offset  int
	done    bool
	release chan struct{}
}

func (d *headroomTUN) BatchSize() int { return 1 }

func (d *headroomTUN) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	d.mu.Lock()
	if d.done {
		d.mu.Unlock()
		<-d.release
		return 0, os.ErrClosed
	}
	d.done = true
	d.offset = offset
	d.mu.Unlock()
	const pktLen = 8
	if offset+pktLen > len(bufs[0]) {
		return 0, fmt.Errorf("tun read offset %d", offset)
	}
	if offset >= 4 {
		copy(bufs[0][offset-4:offset], []byte{0, 0, 0, 2})
	}
	copy(bufs[0][offset:], []byte{0x60, 1, 2, 3, 4, 5, 6, 7})
	sizes[0] = pktLen
	return 1, nil
}

func TestPunchReaderUsesPlatformOffset(t *testing.T) {
	inner := &headroomTUN{release: make(chan struct{})}
	t.Cleanup(func() { close(inner.release) })
	pt := newProcessingTUN(inner, &TUN{punchPoke: make(chan struct{}, 1)})
	bufs := [][]byte{make([]byte, 64)}
	sizes := []int{0}
	type result struct {
		n   int
		err error
	}
	done := make(chan result, 1)
	go func() {
		n, err := pt.Read(bufs, sizes, 16)
		done <- result{n, err}
	}()
	select {
	case r := <-done:
		if r.err != nil || r.n != 1 {
			t.Fatalf("read n=%d err=%v", r.n, r.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out")
	}
	if sizes[0] != 8 {
		t.Fatalf("size %d, want 8", sizes[0])
	}
	got := bufs[0][16 : 16+sizes[0]]
	want := []byte{0x60, 1, 2, 3, 4, 5, 6, 7}
	if !bytes.Equal(got, want) {
		t.Fatalf("packet %v, want %v", got, want)
	}
	inner.mu.Lock()
	off := inner.offset
	inner.mu.Unlock()
	if off != tunReadOffset {
		t.Fatalf("offset %d, want %d", off, tunReadOffset)
	}
}

// TestIngressWriteBatches ...
func TestIngressWriteBatches(t *testing.T) {
	capDev := &captureTUN{}
	pt := newProcessingTUN(capDev, &TUN{})
	for i := 0; i < 40; i++ {
		if _, err := pt.Write([][]byte{tcpIngressBuf(16)}, 16); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(30 * time.Millisecond)
	writes, pkts := capDev.snapshot()
	if pkts != 40 {
		t.Fatalf("packets %d, want 40", pkts)
	}
	if writes < 1 || writes >= 40 {
		t.Fatalf("writes %d, want a batch smaller than one write per packet", writes)
	}
}
