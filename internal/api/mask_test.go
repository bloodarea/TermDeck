// 命令脱敏用例：每类凭据一组正例 + 一组反例，确保「只打码值、不误伤结构」。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 断言同时包含「期望结果」与「不得出现的原文」，避免措辞变化掩盖泄漏。
package api

import (
	"strings"
	"testing"
)

func TestMaskCommand(t *testing.T) {
	longToken := strings.Repeat("ab12", 8) // 32 字符，像 base64/hex
	urlPassword := "url-pass-123"
	// 结构完整但内容无意义的假 PEM，只用来验证「整块丢弃」。
	pemBlock := "-----BEGIN RSA " + "PRIVATE KEY-----\n" +
		"ZmFrZS1rZXktYm9keQ==\n" +
		"-----END RSA " + "PRIVATE KEY-----"
	cases := []struct {
		name      string
		in        string
		want      string
		forbidden []string
	}{
		{
			name: "普通命令原样保留",
			in:   "ls -l /tmp",
			want: "ls -l /tmp",
		},
		{
			name: "ssh 端口参数不误伤",
			in:   "ssh -p 2222 user@host",
			want: "ssh -p 2222 user@host",
		},
		{
			name: "ssh 紧凑端口参数不误伤",
			in:   "ssh -p2222 user@host",
			want: "ssh -p2222 user@host",
		},
		{
			name:      "Authorization Bearer 单引号",
			in:        "curl -H 'Authorization: Bearer tok-abc123' https://api.example.com",
			want:      "curl -H 'Authorization: Bearer ***' https://api.example.com",
			forbidden: []string{"tok-abc123"},
		},
		{
			name:      "Authorization Bearer 不带引号",
			in:        "curl -H Authorization: Bearer tok-abc123 https://api.example.com",
			want:      "curl -H Authorization: Bearer *** https://api.example.com",
			forbidden: []string{"tok-abc123"},
		},
		{
			name:      "Authorization Basic",
			in:        "Authorization: Basic dXNlcjpwYXNzd29yZA==",
			want:      "Authorization: Basic ***",
			forbidden: []string{"dXNlcjpwYXNzd29yZA=="},
		},
		{
			name: "Authorization 只有 scheme 时原样保留",
			in:   "Authorization: Bearer",
			want: "Authorization: Bearer",
		},
		{
			name:      "--header 里的 X-Api-Key",
			in:        `curl --header "X-Api-Key: api-key-value" https://x`,
			want:      `curl --header "X-Api-Key: ***" https://x`,
			forbidden: []string{"api-key-value"},
		},
		{
			name:      "Cookie 头整段打码（含分号与空格）",
			in:        `curl -H "Cookie: session=abc; theme=dark" https://x`,
			want:      `curl -H "Cookie: ***" https://x`,
			forbidden: []string{"session=abc", "theme=dark"},
		},
		{
			name:      "mysql 紧凑 -p",
			in:        "mysql -u root -pS3cret db",
			want:      "mysql -u root -p*** db",
			forbidden: []string{"S3cret"},
		},
		{
			name:      "mysqldump 分离 -p",
			in:        "mysqldump -u root -p S3cret db",
			want:      "mysqldump -u root -p *** db",
			forbidden: []string{"S3cret"},
		},
		{
			name:      "sshpass 分离 -p",
			in:        "sshpass -p hunter2 ssh user@host",
			want:      "sshpass -p *** ssh user@host",
			forbidden: []string{"hunter2"},
		},
		{
			name: "mysql 单独 -p 表示交互输入，原样保留",
			in:   "mysql -u root -p",
			want: "mysql -u root -p",
		},
		{
			name: "mysql -p 后面紧跟其它参数时不误伤",
			in:   "mysql -p -h dbhost",
			want: "mysql -p -h dbhost",
		},
		{
			name:      "环境变量 _TOKEN",
			in:        "APP_TOKEN=abc123 ./run.sh",
			want:      "APP_TOKEN=*** ./run.sh",
			forbidden: []string{"abc123"},
		},
		{
			name:      "export GITHUB_TOKEN",
			in:        "export GITHUB_TOKEN=ghp_abcdef",
			want:      "export GITHUB_TOKEN=***",
			forbidden: []string{"ghp_abcdef"},
		},
		{
			name:      "带引号的环境变量值",
			in:        "DB_PASSWORD='p@ss w0rd' psql",
			want:      "DB_PASSWORD='***' psql",
			forbidden: []string{"p@ss w0rd"},
		},
		{
			name: "非凭据名字的环境变量保留",
			in:   "MONKEY=banana PATH=/usr/local/bin:$PATH",
			want: "MONKEY=banana PATH=/usr/local/bin:$PATH",
		},
		{
			// 判断：commit message 里的 token=abc 无法与真实赋值区分，按 fail-closed 打码，
			// 代价只是丢掉一句提交说明里的值，换来「不会漏掉真凭据」。
			name:      "commit message 里的 token=abc 按凭据打码",
			in:        `git commit -m "add token=abc"`,
			want:      `git commit -m "add token=***"`,
			forbidden: []string{"token=abc"},
		},
		{
			name:      "URL userinfo 密码",
			in:        "psql postgres://admin:" + urlPassword + "@db:5432/app",
			want:      "psql postgres://admin:***@db:5432/app",
			forbidden: []string{urlPassword},
		},
		{
			name:      "URL userinfo 密码（https）",
			in:        "curl https://deploy:" + urlPassword + "@host/path",
			want:      "curl https://deploy:***@host/path",
			forbidden: []string{urlPassword},
		},
		{
			name:      "私钥块整块替换",
			in:        "echo '" + pemBlock + "' > k",
			want:      "echo '<private key blocked>' > k",
			forbidden: []string{"ZmFrZS1rZXktYm9keQ=="},
		},
		{
			name:      "--password= 形式",
			in:        "--password=PlainValue cmd",
			want:      "--password=*** cmd",
			forbidden: []string{"PlainValue"},
		},
		{
			name:      "--password 分离形式",
			in:        "--password PlainValue cmd",
			want:      "--password *** cmd",
			forbidden: []string{"PlainValue"},
		},
		{
			name:      "--token= 形式",
			in:        "--token=abc123 --verbose",
			want:      "--token=*** --verbose",
			forbidden: []string{"abc123"},
		},
		{
			name:      "--api-key 形式",
			in:        "--api-key abc123 cmd",
			want:      "--api-key *** cmd",
			forbidden: []string{"abc123"},
		},
		{
			name:      "--secret 形式",
			in:        "--secret abc123",
			want:      "--secret ***",
			forbidden: []string{"abc123"},
		},
		{
			name: "不是凭据参数的 --password-file 保留",
			in:   "--password-file=/tmp/p cmd",
			want: "--password-file=/tmp/p cmd",
		},
		{
			name:      "key 后跟长 base64/hex 串",
			in:        "key: " + longToken,
			want:      "key: ***",
			forbidden: []string{longToken},
		},
		{
			name: "key 后跟短值不改",
			in:   "key: short",
			want: "key: short",
		},
		{
			name:      "token 后跟长值（冒号形式）",
			in:        "token: " + longToken,
			want:      "token: ***",
			forbidden: []string{longToken},
		},
		{
			name: "控制字符折叠为空格",
			in:   "ls\x00 -l\r\n",
			want: "ls -l",
		},
		{
			name: "空白命令",
			in:   " \r\n\t ",
			want: "",
		},
	}
	if len(cases) < 15 {
		t.Fatalf("脱敏用例不足：%d", len(cases))
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := MaskCommand(tc.in)
			if got != tc.want {
				t.Fatal("masked command structure differs from the exact expected result")
			}
			for _, secret := range tc.forbidden {
				if strings.Contains(got, secret) {
					t.Fatal("masked command retained a forbidden test value")
				}
			}
		})
	}
}

func TestMaskCommandTruncation(t *testing.T) {
	got, truncated := MaskCommandLine(strings.Repeat("a", 5000))
	if !truncated || len(got) != MaxAuditCommandBytes {
		t.Fatalf("ASCII 截断异常：truncated=%v len=%d", truncated, len(got))
	}
	got, truncated = MaskCommandLine(strings.Repeat("中", 2000))
	if !truncated || len(got) > MaxAuditCommandBytes || len(got)%3 != 0 {
		t.Fatalf("UTF-8 截断异常：truncated=%v len=%d", truncated, len(got))
	}
	if _, truncated = MaskCommandLine("ls -l"); truncated {
		t.Fatal("短命令不应标记截断")
	}
	// 截断必须发生在打码之后：超长尾巴上的凭据也不能整段保留。
	got, _ = MaskCommandLine(strings.Repeat("x ", 2100) + "--password=LeakedValue")
	if strings.Contains(got, "LeakedValue") {
		t.Fatal("截断前未完成打码")
	}
	got, truncated = MaskCommandLine("--token=" + strings.Repeat("FakeValue01", 600))
	if truncated || got != "--token=***" {
		t.Fatal("masking must precede the length check")
	}
}

func TestMaskCommandStructuralRegressions(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"curl short user", "curl -u user:fakePass01 https://example.test", "curl -u user:*** https://example.test"},
		{"curl user secret placeholder", "curl -u user:password https://example.test", "curl -u user:*** https://example.test"},
		{"curl long user", "curl --user user:fakePass02 https://example.test", "curl --user user:*** https://example.test"},
		{"curl user equals", "curl --user=user:fakePass03 https://example.test", "curl --user=user:*** https://example.test"},
		{"curl quoted user", `curl -u "user:fake Pass04" https://example.test`, `curl -u "user:***" https://example.test`},
		{"curl user without colon", "curl -u fakePass05 https://example.test", "curl -u *** https://example.test"},
		{"curl long user without colon", "curl --user fakePass06 https://example.test", "curl --user *** https://example.test"},
		{"header equals api key", "curl -H X-Api-Key=fakeKey02 tail -f /var/log/syslog", "curl -H X-Api-Key=*** tail -f /var/log/syslog"},
		{"header equals authorization", "curl -H Authorization=Bearer x https://example.test", "curl -H Authorization=Bearer *** https://example.test"},
		{"header equals quoted authorization", `curl -H "Authorization=Bearer fakeBearer01" https://example.test`, `curl -H "Authorization=Bearer ***" https://example.test`},
		{"curl short cookie", "curl -b sid=fakeCookie01 https://example.test", "curl -b sid=*** https://example.test"},
		{"curl long cookie", "curl --cookie sid=fakeCookie02 https://example.test", "curl --cookie sid=*** https://example.test"},
		{"curl quoted cookies", `curl --cookie 'sid=fakeCookie03; theme=fakeCookie04' https://example.test`, `curl --cookie 'sid=***; theme=***' https://example.test`},
		{"unmatched earlier quote preserves tail", "echo don't; curl -H X-Api-Key: fakeKey03 tail -f /var/log/syslog", "echo don't; curl -H X-Api-Key: *** tail -f /var/log/syslog"},
		{"unmatched value quote preserves tail", `curl -H X-Api-Key: "fakeKey04 tail -f /var/log/syslog`, "curl -H X-Api-Key: *** tail -f /var/log/syslog"},
		{"unmatched quote authorization preserves tail", "echo don't; curl -H Authorization: Bearer fakeBearer02 tail -f /var/log/syslog", "echo don't; curl -H Authorization: Bearer *** tail -f /var/log/syslog"},
		{"stray apostrophe before later quotes", "echo don't; curl -H X-Api-Key: fakeKey05 tail -f '/var/log/syslog'", "echo don't; curl -H X-Api-Key: *** tail -f '/var/log/syslog'"},
		{"unclosed authorization value quote", `curl -H Authorization: "Bearer fakeBearer04 tail -f /var/log/syslog`, "curl -H Authorization: Bearer *** tail -f /var/log/syslog"},
		// With no END marker no boundary distinguishes key material from later
		// arguments. Mask through EOF rather than risk leaking a partial key.
		{"unclosed private key fail closed", "ssh-keygen -y -f k -----BEGIN RSA PRIVATE KEY----- fakeBody01 tail -f /var/log/syslog", "ssh-keygen -y -f k <private key blocked>"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertMaskedCommand(t, tc.in, tc.want)
		})
	}
}

func TestMaskCommandCredentialFormats(t *testing.T) {
	// Repeated Fake chunks are intentionally synthetic, never live credentials.
	fake := func(prefix string, n int) string {
		return prefix + strings.Repeat("Fake01", (n+5)/6)[:n]
	}
	github := fake("ghp_", 36)
	jwt := strings.Join([]string{"eyJFake00", "eyJFake01", "fakeSig01"}, ".")
	cases := []struct {
		name, in, want string
	}{
		{"github", "echo " + github + " done", "echo *** done"},
		{"openai", "echo " + fake("sk-", 24) + " done", "echo *** done"},
		{"google", "echo " + fake("AIza", 35) + " done", "echo *** done"},
		{"slack", "echo " + fake("xoxb-", 24) + " done", "echo *** done"},
		{"stripe", "echo " + fake("sk_test_", 24) + " done", "echo *** done"},
		{"aws AKIA", "echo AKIA" + strings.Repeat("FAKE", 4) + " done", "echo *** done"},
		{"aliyun", "echo " + fake("LTAI", 16) + " done", "echo *** done"},
		{"tencent", "echo " + fake("AKID", 32) + " done", "echo *** done"},
		{"jwt", "echo " + jwt + " done", "echo *** done"},
		{"bearer", "echo Bearer fakeBearer03 done", "echo Bearer *** done"},
		{"basic", "echo Basic ZmFrZTp2YWx1ZQ== done", "echo Basic *** done"},
		{"query secret", "curl 'https://example.test/?sig=fakeSignature01&mode=demo'", "curl 'https://example.test/?sig=***&mode=demo'"},
		{"assignment credential", "echo credential=fakeCredential01 done", "echo credential=*** done"},
		{"token as URL username", "git clone https://" + github + "@github.com/example/repo.git", "git clone https://***@github.com/example/repo.git"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertMaskedCommand(t, tc.in, tc.want)
		})
	}
}

func TestMaskCommandBenignInputs(t *testing.T) {
	cases := []struct{ name, in string }{
		{"ssh port", "ssh -p 2222 user@host"},
		{"ssh attached port", "ssh -p2222 user@host"},
		{"password file", "--password-file=/tmp/p"},
		{"mysql prompt", "mysql -p -h db"},
		{"monkey assignment", "MONKEY=banana"},
		{"version", "echo v1.27.3"},
		{"loopback endpoint", "curl http://127.0.0.1:49467"},
		{"git sha40", "git show " + strings.Repeat("ab12", 10)},
		{"git sha64", "git show " + strings.Repeat("ab12", 16)},
		{"business id32", "tool --id " + strings.Repeat("Biz0", 8)},
		{"base64 image", "render data:image/png;base64," + strings.Repeat("YWJj", 20)},
		{"ordinary path and flags", "tool --input /tmp/example.txt --format plain --count 32"},
		{"non curl user option", "id -u fakeUser01"},
		{"cookie file path", "curl -b /tmp/cookies.txt https://example.test"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertMaskedCommand(t, tc.in, tc.in)
		})
	}
}

func TestMaskCommandLineIdempotent(t *testing.T) {
	for i, in := range []string{
		`curl -u user:fakePass01 --cookie 'sid=fakeCookie01' -H 'Authorization: Bearer fakeBearer01' https://example.test/?sig=fakeSignature01`,
		"echo don't; curl -H X-Api-Key: fakeKey03 tail -f /var/log/syslog",
		"echo -----BEGIN RSA PRIVATE KEY----- fakeBody01",
		"echo " + strings.Repeat("中", 2000),
	} {
		first, _ := MaskCommandLine(in)
		second, truncated := MaskCommandLine(first)
		if second != first || truncated {
			t.Fatalf("second masking changed an already masked command (case %d)", i)
		}
	}
}

func assertMaskedCommand(t *testing.T, in, want string) {
	t.Helper()
	got, truncated := MaskCommandLine(in)
	if got != want || truncated {
		t.Fatal("masked command differs from the exact expected structure")
	}
	second, truncatedAgain := MaskCommandLine(got)
	if second != got || truncatedAgain {
		t.Fatal("masking is not idempotent")
	}
}
