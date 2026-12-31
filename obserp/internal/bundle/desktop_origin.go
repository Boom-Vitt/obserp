package bundle

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

const desktopPortFile = "desktop.port"

// PreferredERPOrigin is read-only so CLI discovery also works while the GUI owns the profile.
func PreferredERPOrigin(data string) (string, error) {
	origin, _, err := preferredOrigin(data, "3100")
	return origin, err
}

func preferredOrigin(data, defaultPort string) (origin string, pinned bool, err error) {
	port, err := configuredPort("OBSERP_ERP_PORT", "")
	if err != nil {
		return "", true, err
	}
	if raw := os.Getenv("OBSERP_ERP_URL"); raw != "" {
		cfg, err := ValidateConfig(raw)
		if err != nil {
			return "", true, err
		}
		if port != "" && port != mustERPPort(cfg.ERPOrigin) {
			return "", true, errors.New("OBSERP_ERP_URL และ OBSERP_ERP_PORT ต้องระบุพอร์ตเดียวกัน")
		}
		return cfg.ERPOrigin, true, nil
	}
	if port != "" {
		return "http://localhost:" + port, true, nil
	}
	body, err := privateRead(filepath.Join(secretsDir(data), desktopPortFile))
	if errors.Is(err, os.ErrNotExist) {
		return "http://localhost:" + defaultPort, false, nil
	}
	if err != nil {
		return "", true, err
	}
	n, err := strconv.Atoi(string(body))
	if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != string(body) {
		return "", true, errors.New("พอร์ต ERP ที่บันทึกไว้ใช้ไม่ได้ ให้กำหนด OBSERP_ERP_URL เป็นที่อยู่ loopback ของโปรไฟล์นี้")
	}
	return "http://localhost:" + string(body), false, nil
}

// Called under the profile lease. Explicit port/URL overrides never move.
func installedOrigin(data string, profile persistedRuntime, defaultPort string) (string, error) {
	origin, pinned, err := preferredOrigin(data, defaultPort)
	if err != nil {
		return "", err
	}
	cfg, err := ValidateConfig(origin)
	if err != nil {
		return "", err
	}
	if pinned {
		return origin, nil
	}
	if err := probeDesktopPort(mustERPPort(origin)); err == nil {
		return origin, nil
	} else if !errors.Is(err, syscall.EADDRINUSE) {
		return "", err
	}
	for range 8 {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return "", err
		}
		port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
		_ = ln.Close()
		candidate := "http://localhost:" + port
		if _, err := ValidateConfig(candidate); err != nil || probeDesktopPort(port) != nil {
			continue
		}
		if err := replacePrivateFile(secretsDir(data), desktopPortFile, []byte(port)); err != nil {
			return "", err
		}
		if profile.PublicOrigin != "" || cfg.PublicOrigin != "" {
			fmt.Fprintf(os.Stderr, "พอร์ต ERP เปลี่ยนเป็น %s สำหรับเครื่องนี้ ตรวจสอบปลายทางของเครื่องที่จับคู่ใน Settings → Network และปรับพร็อกซีให้ชี้ไปที่ http://127.0.0.1:%s\n", port, port)
		}
		return candidate, nil
	}
	return "", errors.New("ไม่พบพอร์ตว่างสำหรับ ERP ให้กำหนด OBSERP_ERP_URL เป็นที่อยู่ loopback และพอร์ตว่าง แล้วเปิดแอปอีกครั้ง")
}

// The service binds IPv4; a localhost browser may prefer IPv6.
func probeDesktopPort(port string) error {
	ln, err := net.Listen("tcp4", "127.0.0.1:"+port)
	if err != nil {
		return err
	}
	defer ln.Close()
	return probeIPv6Port(port)
}

func probeIPv6Port(port string) error {
	v6, err := net.Listen("tcp6", "[::1]:"+port)
	if err == nil {
		return v6.Close()
	}
	if errors.Is(err, syscall.EAFNOSUPPORT) || errors.Is(err, syscall.EADDRNOTAVAIL) {
		return nil
	}
	return err
}

func portUnavailable(port string, cfg RuntimeConfig) error {
	key := map[string]string{
		cfg.PGPort: "OBSERP_PG_PORT", cfg.APIPort: "OBSERP_API_PORT",
		cfg.AuthPort: "OBSERP_AUTH_PORT", cfg.RESTPort: "OBSERP_REST_PORT",
		cfg.LocalAuthPort: "OBSERP_LOCAL_AUTH_PORT", mustERPPort(cfg.ERPOrigin): "OBSERP_ERP_URL",
	}[port]
	return fmt.Errorf("พอร์ต %s ใช้งานไม่ได้ ให้ผู้ดูแลตรวจสอบ %s และเลือกพอร์ตว่างสำหรับโปรไฟล์เดิม หากมีเครื่องที่จับคู่ให้ปรับปลายทางให้ตรงกันแล้วเปิดแอปอีกครั้ง", port, key)
}
