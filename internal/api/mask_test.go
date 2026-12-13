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
				t.Fatalf("MaskCommand(%q) = %q, want %q", tc.in, got, tc.want)
			}
			for _, secret := range tc.forbidden {
				if strings.Contains(got, secret) {
					t.Fatalf("MaskCommand(%q) leaked %q: %q", tc.in, secret, got)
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
		t.Fatalf("截断前未完成打码：%q", got)
	}
}
