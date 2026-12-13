package ssh

import (
	"io"
	"net"
	"testing"
	"time"
)

func TestSOCKS5ConnectAddressForms(t *testing.T) {
	tests := []struct {
		name    string
		address []byte
		want    string
	}{
		{"ipv4", []byte{1, 127, 0, 0, 1, 0x28, 0x23}, "127.0.0.1:10275"},
		{"ipv6", []byte{4, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0x50}, "[::1]:80"},
		{"domain", []byte{3, 13, 't', 'e', 'r', 'm', 'd', 'e', 'c', 'k', '.', 't', 'e', 's', 't', 0x01, 0xbb}, "termdeck.test:443"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client, server := net.Pipe()
			defer client.Close()
			defer server.Close()
			result := make(chan struct {
				addr string
				err  error
			}, 1)
			go func() {
				addr, err := socks5Target(server, "", "")
				result <- struct {
					addr string
					err  error
				}{addr, err}
			}()
			go func() {
				_, _ = client.Write([]byte{5, 1, 0})
				var method [2]byte
				_, _ = io.ReadFull(client, method[:])
				if method != [2]byte{5, 0} {
					return
				}
				_, _ = client.Write(append([]byte{5, 1, 0}, tc.address...))
			}()
			select {
			case got := <-result:
				if got.err != nil || got.addr != tc.want {
					t.Fatalf("target = %q, err=%v; want %q", got.addr, got.err, tc.want)
				}
			case <-time.After(time.Second):
				t.Fatal("SOCKS5 request timed out")
			}
		})
	}
}

func TestSOCKS5UsernamePassword(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	result := make(chan struct {
		addr string
		err  error
	}, 1)
	go func() {
		addr, err := socks5Target(server, "proxy-user", "proxy-pass")
		result <- struct {
			addr string
			err  error
		}{addr, err}
	}()
	_, _ = client.Write([]byte{5, 1, 2})
	var selected [2]byte
	if _, err := io.ReadFull(client, selected[:]); err != nil || selected != [2]byte{5, 2} {
		t.Fatalf("username/password method not selected: %v %v", selected, err)
	}
	auth := []byte{1, 10}
	auth = append(auth, []byte("proxy-user")...)
	auth = append(auth, byte(len("proxy-pass")))
	auth = append(auth, []byte("proxy-pass")...)
	_, _ = client.Write(auth)
	var authReply [2]byte
	if _, err := io.ReadFull(client, authReply[:]); err != nil || authReply != [2]byte{1, 0} {
		t.Fatalf("auth failed: %v %v", authReply, err)
	}
	_, _ = client.Write([]byte{5, 1, 0, 1, 127, 0, 0, 1, 0x01, 0xbb})
	got := <-result
	if got.err != nil || got.addr != "127.0.0.1:443" {
		t.Fatalf("target=%q err=%v", got.addr, got.err)
	}
}

func TestRelayForwardWithNetPipe(t *testing.T) {
	client, forward := net.Pipe()
	dialed, service := net.Pipe()
	done := make(chan struct{})
	go func() { relayForward(forward, dialed); close(done) }()
	defer client.Close()
	defer service.Close()
	_ = client.SetDeadline(time.Now().Add(time.Second))
	_ = service.SetDeadline(time.Now().Add(time.Second))
	go func() { _, _ = io.WriteString(client, "ping") }()
	request := make([]byte, 4)
	if _, err := io.ReadFull(service, request); err != nil || string(request) != "ping" {
		t.Fatalf("request=%q err=%v", request, err)
	}
	go func() { _, _ = io.WriteString(service, "TERMDECK-PONG") }()
	reply := make([]byte, len("TERMDECK-PONG"))
	if _, err := io.ReadFull(client, reply); err != nil || string(reply) != "TERMDECK-PONG" {
		t.Fatalf("reply=%q err=%v", reply, err)
	}
	_ = client.Close()
	_ = service.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("relay did not stop after peers closed")
	}
}
