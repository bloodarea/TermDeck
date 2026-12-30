// Snapshot per-user SFTP settings when a transfer is created.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package transfer

// Zero values preserve automatic sizing and adaptive downloads.
type Tuning struct {
	Window      int
	Connections int
}

func TransferTuning(prefs map[string]any, direction string) Tuning {
	integer := func(key string, low, high, fallback int) int {
		n, ok := prefs[key].(float64)
		if !ok || n < float64(low) || n > float64(high) || float64(int(n)) != n {
			return fallback
		}
		return int(n)
	}
	if direction == "upload" && prefs["sftpUploadAuto"] == false {
		return Tuning{Window: integer("sftpUploadKiB", 32, 2048, 1024) << 10}
	}
	if direction == "download" && prefs["sftpDownloadAuto"] == false {
		return Tuning{Window: integer("sftpDownloadKiB", 32, 2048, 2048) << 10,
			Connections: integer("sftpDownloadConnections", 1, 64, 4)}
	}
	return Tuning{}
}
