package license

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
)

// 指纹只用于把授权绑定到具体设备，不采集任何个人信息：
// 取系统级唯一标识（或主机名 + 首个物理网卡 MAC）做 SHA-256 后截断，
// 既保持稳定，又不暴露原始标识。
var (
	fpOnce  sync.Once
	fpValue string
)

// Fingerprint 返回本机设备指纹（32 位十六进制）。
func Fingerprint() string {
	fpOnce.Do(func() {
		if raw := rawMachineID(); raw != "" {
			fpValue = hashFingerprint("id:" + raw)
			return
		}
		fpValue = hashFingerprint("host:" + hostname() + "|mac:" + firstMAC())
	})
	return fpValue
}

// FingerprintMatches 判断授权中绑定的指纹是否属于本机。
// 授权未绑定（为空）时视为匹配。
func FingerprintMatches(bound string) bool {
	bound = strings.TrimSpace(bound)
	return bound == "" || strings.EqualFold(bound, Fingerprint())
}

func hashFingerprint(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])[:32]
}

func rawMachineID() string {
	switch runtime.GOOS {
	case "linux":
		for _, path := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
			if v := readTrimmed(path); v != "" {
				return v
			}
		}
	case "darwin":
		out, err := exec.Command("ioreg", "-rd1", "-c", "IOPlatformExpertDevice").Output()
		if err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				if strings.Contains(line, "IOPlatformUUID") {
					if v := lastQuoted(line); v != "" {
						return v
					}
				}
			}
		}
	case "windows":
		// MachineGuid 由系统安装时生成，重装系统或克隆镜像才会变化
		out, err := exec.Command("reg", "query", `HKLM\SOFTWARE\Microsoft\Cryptography`, "/v", "MachineGuid").Output()
		if err == nil {
			if fields := strings.Fields(string(out)); len(fields) > 0 {
				return fields[len(fields)-1]
			}
		}
	}
	return ""
}

func readTrimmed(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func hostname() string {
	name, err := os.Hostname()
	if err != nil {
		return ""
	}
	return name
}

// firstMAC 取首个非回环网卡的硬件地址，作为系统级 ID 缺失时的回退。
func firstMAC() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 || len(iface.HardwareAddr) == 0 {
			continue
		}
		return iface.HardwareAddr.String()
	}
	return ""
}

// lastQuoted 取一行中最后一个引号内的值，用于解析 ioreg 输出。
func lastQuoted(line string) string {
	parts := strings.Split(line, `"`)
	for i := len(parts) - 1; i >= 0; i-- {
		if v := strings.TrimSpace(parts[i]); v != "" {
			return v
		}
	}
	return ""
}

// shortFingerprint 用于提示文案，只展示前 8 位。
func shortFingerprint(fp string) string {
	if len(fp) <= 8 {
		return fp
	}
	return fp[:8] + "…"
}
