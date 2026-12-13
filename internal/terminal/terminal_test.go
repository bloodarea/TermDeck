// Terminal tests cover bounded protocol encoding, multiplexing and cancellation cleanup.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package terminal

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	sshhub "termdeck/internal/ssh"
)

func TestMessageCodecAndLimits(t *testing.T) {
	m := Message(TypeData, "s1", "tab-1", map[string]string{"data": base64.StdEncoding.EncodeToString([]byte("终端\r\n"))})
	raw, e := Encode(m)
	if e != nil {
		t.Fatal(e)
	}
	got, e := Decode(raw)
	if e != nil || got.ChannelID != "tab-1" || got.SessionID != "s1" || got.Type != TypeData {
		t.Fatal("round trip failed")
	}
	if _, e = Decode([]byte(strings.Repeat(" ", MaxMessageSize+1))); !errors.Is(e, ErrTooLarge) {
		t.Fatal("oversize accepted")
	}
	if _, e = Encode(Message(TypeData, "s", "c", map[string]string{"data": strings.Repeat("x", MaxMessageSize)})); !errors.Is(e, ErrTooLarge) {
		t.Fatal("oversize output accepted")
	}
	for _, raw := range []string{`{}`, `not json`, `{"type":1}`} {
		if _, e = Decode([]byte(raw)); e == nil {
			t.Fatal("invalid envelope accepted")
		}
	}
}

type fakeChannel struct {
	out    io.Writer
	done   chan struct{}
	writes chan string
	resize chan [2]int
	once   sync.Once
	block  bool
}

func (f *fakeChannel) Write(p []byte) (int, error) {
	if f.block {
		<-f.done
		return 0, io.ErrClosedPipe
	}
	f.writes <- string(p)
	_, e := f.out.Write(p)
	return len(p), e
}
func (f *fakeChannel) Close() error                { f.once.Do(func() { close(f.done) }); return nil }
func (f *fakeChannel) Resize(cols, rows int) error { f.resize <- [2]int{cols, rows}; return nil }
func (f *fakeChannel) Wait() error                 { <-f.done; return nil }
func receive(t *testing.T, ch <-chan Envelope, typ, id string) Envelope {
	t.Helper()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		select {
		case m := <-ch:
			if m.Type == typ && m.ChannelID == id {
				return m
			}
		case <-timer.C:
			t.Fatalf("missing %s for %s", typ, id)
			return Envelope{}
		}
	}
}
func state(t *testing.T, ch <-chan Envelope, id string, want State) {
	t.Helper()
	m := receive(t, ch, TypeState, id)
	var p struct {
		State State `json:"state"`
	}
	if e := json.Unmarshal(m.Payload, &p); e != nil || p.State != want {
		t.Fatalf("want %s got %s", want, m.Payload)
	}
}
func TestManagerLifecycle(t *testing.T) {
	events := make(chan Envelope, 100)
	made := make(chan *fakeChannel, 3)
	manager := NewManagerWithFactory(context.Background(), func(_ context.Context, _ string, cols, rows int, out io.Writer) (Channel, error) {
		if cols != 120 || rows != 30 {
			t.Error("size not forwarded")
		}
		f := &fakeChannel{out: out, done: make(chan struct{}), writes: make(chan string, 10), resize: make(chan [2]int, 10)}
		made <- f
		return f, nil
	}, func(m Envelope) { events <- m })
	defer manager.CloseAll()
	if e := manager.Open("s1", "tab-1", 120, 30); e != nil {
		t.Fatal(e)
	}
	state(t, events, "tab-1", StateConnecting)
	state(t, events, "tab-1", StateConnected)
	first := <-made
	if e := manager.Open("s1", "tab-1", 120, 30); e != ErrInvalid {
		t.Fatal("duplicate id accepted")
	}
	if e := manager.Write("tab-1", []byte("ping\r")); e != nil {
		t.Fatal(e)
	}
	data := receive(t, events, TypeData, "tab-1")
	var payload struct {
		Data string `json:"data"`
	}
	_ = json.Unmarshal(data.Payload, &payload)
	decoded, e := base64.StdEncoding.DecodeString(payload.Data)
	if e != nil || string(decoded) != "ping\r" {
		t.Fatal("data is not base64 round trip")
	}
	if e = manager.Resize("tab-1", 80, 24); e != nil {
		t.Fatal(e)
	}
	if size := <-first.resize; size != [2]int{80, 24} {
		t.Fatal("size reordered")
	}
	if e = manager.Open("s1", "tab-2", 120, 30); e != nil {
		t.Fatal(e)
	}
	state(t, events, "tab-2", StateConnecting)
	state(t, events, "tab-2", StateConnected)
	second := <-made
	if e = manager.Close("tab-1"); e != nil {
		t.Fatal(e)
	}
	state(t, events, "tab-1", StateDisconnected)
	receive(t, events, TypeClose, "tab-1")
	if e = manager.Write("tab-1", []byte("x")); !errors.Is(e, sshhub.ErrNotConnected) {
		t.Fatal("closed channel writable")
	}
	if e = manager.Write("tab-2", []byte("still alive")); e != nil {
		t.Fatal("other channel closed")
	}
	receive(t, events, TypeData, "tab-2")
	_ = second.Close()
	receive(t, events, TypeExit, "tab-2")
	state(t, events, "tab-2", StateDisconnected)
	if e = manager.CloseAll(); e != nil {
		t.Fatal(e)
	}
	if manager.Open("s1", "new", 80, 24) == nil {
		t.Fatal("closed manager reopened")
	}
}
func TestManagerCancelPendingAndBackpressure(t *testing.T) {
	events := make(chan Envelope, 100)
	pending := NewManagerWithFactory(context.Background(), func(ctx context.Context, _ string, _, _ int, _ io.Writer) (Channel, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}, func(m Envelope) { events <- m })
	if e := pending.Open("s", "pending", 80, 24); e != nil {
		t.Fatal(e)
	}
	done := make(chan struct{})
	go func() { _ = pending.CloseAll(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("pending goroutine leaked")
	}
	manager := NewManagerWithFactory(context.Background(), func(_ context.Context, _ string, _, _ int, out io.Writer) (Channel, error) {
		return &fakeChannel{out: out, done: make(chan struct{}), block: true}, nil
	}, func(m Envelope) { events <- m })
	if e := manager.Open("s", "slow", 80, 24); e != nil {
		t.Fatal(e)
	}
	state(t, events, "slow", StateConnecting)
	state(t, events, "slow", StateConnected)
	full := false
	for i := 0; i < 100; i++ {
		if e := manager.Write("slow", []byte("x")); e == ErrBackpressure {
			full = true
			break
		}
	}
	if !full {
		t.Fatal("input queue unbounded")
	}
	if e := manager.Write("slow", make([]byte, MaxMessageSize+1)); e != ErrTooLarge {
		t.Fatal("large write accepted")
	}
	done = make(chan struct{})
	go func() { _ = manager.CloseAll(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("blocked writer leaked")
	}
}
