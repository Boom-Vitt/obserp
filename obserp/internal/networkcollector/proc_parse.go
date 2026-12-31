package networkcollector

import (
	"encoding/binary"
	"encoding/hex"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

const linuxTCPEstablished = "01"

type procSocket struct {
	LocalAddr  netip.Addr
	LocalPort  uint16
	RemoteAddr netip.Addr
	RemotePort uint16
	Inode      uint64
}

type procOwner struct {
	PID     int
	Process string
}

func parseProcNetTCP(data []byte, isV6 bool, wantUID uint32) ([]procSocket, error) {
	lines := strings.Split(string(data), "\n")
	if len(lines) == 0 {
		return nil, errSnapshot
	}
	var out []procSocket
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) < 10 {
			continue
		}
		if strings.ToUpper(fields[3]) != linuxTCPEstablished {
			continue
		}
		uidVal, err := strconv.ParseUint(fields[7], 10, 32)
		if err != nil || uint32(uidVal) != wantUID {
			continue
		}
		inode, err := strconv.ParseUint(fields[9], 10, 64)
		if err != nil || inode == 0 {
			continue
		}
		la, lp, ok1 := parseProcEndpoint(fields[1], isV6)
		ra, rp, ok2 := parseProcEndpoint(fields[2], isV6)
		if !ok1 || !ok2 {
			continue
		}
		out = append(out, procSocket{
			LocalAddr:  la,
			LocalPort:  lp,
			RemoteAddr: ra,
			RemotePort: rp,
			Inode:      inode,
		})
	}
	return out, nil
}

func parseProcEndpoint(token string, isV6 bool) (netip.Addr, uint16, bool) {
	addrHex, portHex, ok := strings.Cut(token, ":")
	if !ok || len(portHex) != 4 {
		return netip.Addr{}, 0, false
	}
	portVal, err := strconv.ParseUint(portHex, 16, 16)
	if err != nil || portVal == 0 {
		return netip.Addr{}, 0, false
	}
	raw, err := hex.DecodeString(addrHex)
	if err != nil {
		return netip.Addr{}, 0, false
	}
	if !isV6 {
		if len(raw) != 4 {
			return netip.Addr{}, 0, false
		}
		// /proc/net/tcp formats IPv4 as one host-order 32-bit hex integer (little-endian on x86/arm64).
		var b4 [4]byte
		v := binary.LittleEndian.Uint32(raw)
		binary.BigEndian.PutUint32(b4[:], v)
		return netip.AddrFrom4(b4), uint16(portVal), true
	}
	if len(raw) != 16 {
		return netip.Addr{}, 0, false
	}
	// /proc/net/tcp6 formats IPv6 as four 32-bit host-order hex words.
	var b16 [16]byte
	for i := 0; i < 16; i += 4 {
		w := binary.LittleEndian.Uint32(raw[i : i+4])
		binary.BigEndian.PutUint32(b16[i:i+4], w)
	}
	return netip.AddrFrom16(b16), uint16(portVal), true
}

func buildProcReport(sockets []procSocket, owners map[uint64]procOwner, capturedAt time.Time) Report {
	report := newEmptyReport(capturedAt)
	seen := make(map[string]struct{})
	for _, s := range sockets {
		owner, ok := owners[s.Inode]
		if !ok || owner.PID <= 0 {
			continue
		}
		addObservation(&report, seen, s.LocalAddr, s.LocalPort, s.RemoteAddr, s.RemotePort, owner.PID, owner.Process)
	}
	return report
}
