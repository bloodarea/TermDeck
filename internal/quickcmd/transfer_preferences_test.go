// Check SFTP preference bounds for partial updates and backup restore.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package quickcmd

import "testing"

func TestTransferPreferenceBounds(t *testing.T) {
	for _, key := range []string{"sftpUploadAuto", "sftpDownloadAuto"} {
		if !ValidPreference(key, false) || !ValidPreference(key, true) || ValidPreference(key, "true") {
			t.Fatal(key)
		}
	}
	for key, bounds := range map[string][2]float64{
		"sftpUploadKiB": {32, 2048}, "sftpDownloadKiB": {32, 2048}, "sftpDownloadConnections": {1, 64},
	} {
		lo, hi := bounds[0], bounds[1]
		if !ValidPreference(key, lo) || !ValidPreference(key, hi) || ValidPreference(key, lo-1) || ValidPreference(key, hi+1) || ValidPreference(key, lo+0.5) {
			t.Fatal(key)
		}
	}
}
