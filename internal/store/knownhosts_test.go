// Known-host tests verify explicit replacement and atomic audit behavior.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package store

import (
	"context"
	"errors"
	"testing"
)

func TestKnownHostsPersistenceAndAudit(t *testing.T) {
	st, e := Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer st.Close()
	ctx := context.Background()
	k := KnownHost{Host: "localhost", Port: 22, KeyType: "ssh-ed25519", Fingerprint: "SHA256:example", PublicKey: []byte{1, 2, 3}}
	empty, e := st.KnownHosts(ctx, k.Host, k.Port)
	if e != nil || len(empty) != 0 {
		t.Fatal("new host not empty")
	}
	if e = st.SaveKnownHost(ctx, k, false, Audit{Action: "hostkey.trust", Target: "s"}); e != nil {
		t.Fatal(e)
	}
	if e = st.SaveKnownHost(ctx, k, false, Audit{Action: "must.not.commit"}); !errors.Is(e, ErrHostKeyConflict) {
		t.Fatal("trust overwrote existing host")
	}
	k.Fingerprint = "SHA256:replacement"
	k.KeyType = "ssh-rsa"
	if e = st.SaveKnownHost(ctx, k, true, Audit{Action: "hostkey.replace", Target: "s"}); e != nil {
		t.Fatal(e)
	}
	got, e := st.KnownHosts(ctx, k.Host, k.Port)
	if e != nil || len(got) != 1 || got[0].Fingerprint != k.Fingerprint || got[0].KeyType != k.KeyType {
		t.Fatal("replace not persisted")
	}
	audits, e := st.Audits(ctx, 10)
	if e != nil || len(audits) != 2 || audits[0].Action != "hostkey.replace" {
		t.Fatal("audit did not commit atomically")
	}
}
