package ssh

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	xssh "golang.org/x/crypto/ssh"
	"termdeck/internal/session"
	"termdeck/internal/store"
)

// TestForwardSOCKS5LiveTarget is opt-in and only talks to the selected 10422/10423 fixture.
func TestForwardSOCKS5LiveTarget(t *testing.T) {
	dir := os.Getenv("TERMDECK_R5_TARGET")
	if dir == "" {
		t.Skip("TERMDECK_R5_TARGET not selected")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "endpoints.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ep struct {
		Host                string
		SSHPort, TelnetPort int
		Username            string
	}
	if err = json.Unmarshal(raw, &ep); err != nil {
		t.Fatal(err)
	}
	passwordBytes, err := os.ReadFile(filepath.Join(dir, "password.txt"))
	if err != nil {
		t.Fatal("selected target credential unavailable")
	}
	password := strings.TrimSpace(string(passwordBytes))
	known, err := os.ReadFile(filepath.Join(dir, "known_hosts"))
	if err != nil {
		t.Fatal(err)
	}
	_, _, pub, _, _, err := xssh.ParseKnownHosts(known)
	if err != nil {
		t.Fatal(err)
	}
	st, repo, _ := testRepo(t)
	if err = st.SaveKnownHost(context.Background(), store.KnownHost{Host: ep.Host, Port: ep.SSHPort, KeyType: pub.Type(), Fingerprint: xssh.FingerprintSHA256(pub), PublicKey: pub.Marshal()}, false, store.Audit{Action: "integration.trust"}); err != nil {
		t.Fatal(err)
	}
	saved := create(t, repo, session.Session{Name: "R8-forward-live", Host: ep.Host, Port: ep.SSHPort, User: ep.Username, AuthType: session.AuthPassword}, session.Credential{Password: &password})
	hub := New(repo, st)
	defer hub.CloseAll()
	forwards := NewForwards(hub)
	defer forwards.Close()
	forward, err := forwards.Open(context.Background(), Forward{SessionID: saved.ID, Type: "dynamic", ListenHost: "127.0.0.1", ListenPort: 0})
	if err != nil {
		t.Fatal(PublicError(err))
	}
	script := "import socket,sys\ns=socket.create_connection(('127.0.0.1',int(sys.argv[1])),5)\ns.settimeout(8)\ns.sendall(b'\\x05\\x01\\x00')\nassert s.recv(2)==b'\\x05\\x00'\nh=b'127.0.0.1'\ns.sendall(b'\\x05\\x01\\x00\\x03'+bytes([len(h)])+h+int(sys.argv[2]).to_bytes(2,'big'))\nr=s.recv(10)\nassert r[1]==0, r\ns.sendall(b'ping\\r\\n')\ndata=b''\nwhile b'TERMDECK-PONG' not in data: data+=s.recv(4096)\nprint('TERMDECK-PONG')"
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	curlTarget := "http://127.0.0.1:" + strconv.Itoa(ep.TelnetPort)
	_, curlErr := exec.CommandContext(ctx, "curl", "--socks5-hostname", "127.0.0.1:"+strconv.Itoa(forward.ListenPort), curlTarget).CombinedOutput()
	if curlErr == nil {
		t.Fatal("curl unexpectedly treated the Telnet endpoint as HTTP")
	}
	t.Logf("curl --socks5-hostname to Telnet target fails as expected: %v", curlErr)
	output, err := exec.CommandContext(ctx, "python", "-c", script, strconv.Itoa(forward.ListenPort), strconv.Itoa(ep.TelnetPort)).CombinedOutput()
	if err != nil || !strings.Contains(string(output), "TERMDECK-PONG") {
		t.Fatalf("SOCKS5/Python ping failed: %s (%v)", strings.TrimSpace(string(output)), err)
	}
	t.Logf("dynamic SOCKS5 127.0.0.1:%d CONNECT 127.0.0.1:%d => TERMDECK-PONG", forward.ListenPort, ep.TelnetPort)

	// Remote forwarding is intentionally attempted against this constrained fixture.
	remote, err := forwards.Open(context.Background(), Forward{SessionID: saved.ID, Type: "remote", RemoteHost: "127.0.0.1", RemotePort: 0, LocalHost: "127.0.0.1", LocalPort: ep.TelnetPort})
	if err != nil {
		public := PublicError(err)
		if public.Code != "forward_failed" {
			t.Fatalf("remote forwarding failed without readable forward_failed: %#v", public)
		}
		t.Logf("remote tcpip-forward refused by selected SSH fixture: %s", public.Message)
		return
	}
	if remote.RemotePort == 0 {
		t.Fatal("remote port 0 was not replaced with the server-assigned port")
	}
	t.Logf("remote tcpip-forward accepted on assigned port %d", remote.RemotePort)
}
