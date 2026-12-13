// Windows target metrics are collected by native APIs inside the remote SSH process.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// This file is deliberately cross-platform: backend OS must not select the target OS.
package monitor

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"strings"
	"unicode/utf16"
)

// The fixed, credential-free script invokes Win32 on the target, never the backend.
// Keep the encoded command below cmd.exe's 8191-character limit. Each API failure
// leaves only its own field null; native errors and remote text are not returned.
const windowsScript = `$ErrorActionPreference='Stop';$ProgressPreference='SilentlyContinue';if($env:OS -ne 'Windows_NT'){exit 1}
Add-Type -TypeDefinition 'using System;using System.Runtime.InteropServices;public class TDMon{[DllImport("kernel32.dll")]public static extern bool GetSystemTimes(out long i,out long k,out long u);[StructLayout(LayoutKind.Sequential)]public struct M{public uint length,load;public ulong total,avail,page,freepage,virt,freevirt,extended;}[DllImport("kernel32.dll")]public static extern bool GlobalMemoryStatusEx(ref M m);[DllImport("kernel32.dll",CharSet=CharSet.Unicode)]public static extern bool GetDiskFreeSpaceEx(string p,out ulong a,out ulong t,out ulong f);[DllImport("kernel32.dll")]public static extern ulong GetTickCount64();}'
$r=@{cpuPercent=$null;memUsedBytes=$null;memTotalBytes=$null;disks=$null;netRxBps=$null;netTxBps=$null;uptimeSeconds=$null;load1=$null};$e=@();$i=0L;$k=0L;$u=0L;$i2=0L;$k2=0L;$u2=0L
$a=[TDMon]::GetSystemTimes([ref]$i,[ref]$k,[ref]$u);Start-Sleep -Milliseconds 300;$b=[TDMon]::GetSystemTimes([ref]$i2,[ref]$k2,[ref]$u2);$d=($k2-$k)+($u2-$u);$idle=$i2-$i
if($a -and $b -and $d -gt 0 -and $idle -ge 0 -and $idle -le $d){$r.cpuPercent=100.0*(1.0-$idle/[double]$d)}else{$e+='cpu'}
$m=New-Object TDMon+M;$m.length=[Runtime.InteropServices.Marshal]::SizeOf($m);if([TDMon]::GlobalMemoryStatusEx([ref]$m) -and $m.total -gt 0 -and $m.avail -le $m.total){$r.memTotalBytes=$m.total;$r.memUsedBytes=$m.total-$m.avail}else{$e+='memory'}
$drive=$env:SystemDrive+'\';$av=[uint64]0;$total=[uint64]0;$free=[uint64]0;if([TDMon]::GetDiskFreeSpaceEx($drive,[ref]$av,[ref]$total,[ref]$free) -and $total -gt 0 -and $free -le $total){$r.disks=@(@{mount=$drive;usedBytes=$total-$free;totalBytes=$total})}else{$e+='disk'}
$r.uptimeSeconds=[TDMon]::GetTickCount64()/1000.0;$r.errors=@($e);$r|ConvertTo-Json -Compress -Depth 4`

func windowsCommand() string {
	units := utf16.Encode([]rune(windowsScript))
	raw := make([]byte, len(units)*2)
	for i, u := range units {
		binary.LittleEndian.PutUint16(raw[i*2:], u)
	}
	return "powershell.exe -NoLogo -NoProfile -NonInteractive -EncodedCommand " + base64.StdEncoding.EncodeToString(raw)
}

func sampleWindows(ctx context.Context, exec ExecFunc) Sample {
	out, err := exec(ctx, windowsCommand())
	if err != nil {
		return Sample{Status: "unavailable", Errors: []string{"Windows：远端 PowerShell 或原生 API 采集不可用"}}
	}
	return parseWindowsSample(out)
}

func parseWindowsSample(out string) Sample {
	var remote Sample
	if err := json.Unmarshal([]byte(strings.TrimPrefix(strings.TrimSpace(out), "\ufeff")), &remote); err != nil {
		return Sample{Status: "unavailable", Errors: []string{"Windows：远端采样格式无效"}}
	}
	// Do not trust status/errors/collectedAt from a remote process. Reconstruct
	// values from validated fields and use fixed labels rather than raw output.
	s := Sample{Status: "unavailable"}
	successes := 0
	if validFloat(remote.CPUPercent) && *remote.CPUPercent <= 100 {
		s.CPUPercent = remote.CPUPercent
		successes++
	} else {
		s.Errors = append(s.Errors, "CPU：Windows API 采样失败或计数未增长")
	}
	if remote.MemTotalBytes != nil && remote.MemUsedBytes != nil && *remote.MemTotalBytes > 0 && *remote.MemUsedBytes <= *remote.MemTotalBytes {
		s.MemTotalBytes, s.MemUsedBytes = remote.MemTotalBytes, remote.MemUsedBytes
		successes++
	} else {
		s.Errors = append(s.Errors, "内存：GlobalMemoryStatusEx 采样失败")
	}
	if len(remote.Disks) == 1 && remote.Disks[0].Mount != "" && remote.Disks[0].TotalBytes > 0 && remote.Disks[0].UsedBytes <= remote.Disks[0].TotalBytes {
		s.Disks = remote.Disks
		successes++
	} else {
		s.Errors = append(s.Errors, "磁盘：GetDiskFreeSpaceEx 采样失败")
	}
	if validFloat(remote.UptimeSeconds) && *remote.UptimeSeconds > 0 {
		s.UptimeSeconds = remote.UptimeSeconds
		successes++
	} else {
		s.Errors = append(s.Errors, "运行时间：GetTickCount64 采样失败")
	}
	// Windows has no /proc/loadavg equivalent. Network is deliberately unknown,
	// rather than substituting backend traffic or a cumulative byte counter.
	s.Errors = append(s.Errors, "网络：Windows 接口速率暂未采集", "负载：Windows 不提供 Linux load average")
	if successes > 0 {
		s.Status = "partial"
	}
	return s
}

func validFloat(v *float64) bool {
	return v != nil && !math.IsNaN(*v) && !math.IsInf(*v, 0) && *v >= 0
}
