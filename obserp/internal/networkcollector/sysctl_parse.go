package networkcollector

import (
	"encoding/binary"
	"net/netip"
)

const (
	xsoSocket = 0x001
	xsoRcvBuf = 0x002
	xsoSndBuf = 0x004
	xsoStats  = 0x008
	xsoInPCB  = 0x010
	xsoTCPCB  = 0x020

	tcpsEstablished = 4
	inpIPv4         = 0x01
	inpIPv6         = 0x02
)

func roundup64(n uint32) int {
	return int((n + 7) &^ 7)
}

// darwinEstablishedSockets decodes net.inet.tcp.pcblist_n into established
// current-user TCP sockets without spawning any external subprocess.
func darwinEstablishedSockets(raw []byte, wantUID uint32) ([]nativeSocket, error) {
	if len(raw) < 24 {
		return nil, errSnapshot
	}
	xigLen := binary.LittleEndian.Uint32(raw[0:4])
	if xigLen < 24 || int(xigLen) > len(raw) {
		return nil, errSnapshot
	}
	off := roundup64(xigLen)
	var (
		inpcb   []byte
		sock    []byte
		tcpcb   []byte
		results []nativeSocket
	)
	flush := func() {
		if len(inpcb) < 80 || len(sock) < 76 || len(tcpcb) < 40 {
			return
		}
		if int32(binary.LittleEndian.Uint32(tcpcb[36:40])) != tcpsEstablished {
			return
		}
		if binary.LittleEndian.Uint32(sock[64:68]) != wantUID {
			return
		}
		pid := int(int32(binary.LittleEndian.Uint32(sock[68:72])))
		if pid <= 0 {
			return
		}
		rport := binary.BigEndian.Uint16(inpcb[16:18])
		lport := binary.BigEndian.Uint16(inpcb[18:20])
		if lport == 0 || rport == 0 {
			return
		}
		vflag := inpcb[44]
		var laddr, raddr netip.Addr
		switch {
		case vflag&inpIPv4 != 0:
			raddr = netip.AddrFrom4([4]byte(inpcb[60:64]))
			laddr = netip.AddrFrom4([4]byte(inpcb[76:80]))
		case vflag&inpIPv6 != 0:
			var rb, lb [16]byte
			copy(rb[:], inpcb[48:64])
			copy(lb[:], inpcb[64:80])
			clearKAMEScope(&rb)
			clearKAMEScope(&lb)
			raddr = netip.AddrFrom16(rb)
			laddr = netip.AddrFrom16(lb)
		default:
			return
		}
		results = append(results, nativeSocket{
			PID:        pid,
			LocalAddr:  laddr,
			LocalPort:  lport,
			RemoteAddr: raddr,
			RemotePort: rport,
		})
	}

	for off+8 <= len(raw) {
		rlen := binary.LittleEndian.Uint32(raw[off : off+4])
		rkind := binary.LittleEndian.Uint32(raw[off+4 : off+8])
		if rlen < 8 || off+int(rlen) > len(raw) {
			break
		}
		if !isKnownXSOKind(rkind) {
			// Trailing xinpgen sentinel terminates pcblist_n.
			break
		}
		rec := raw[off : off+int(rlen)]
		switch rkind {
		case xsoInPCB:
			flush()
			inpcb, sock, tcpcb = rec, nil, nil
		case xsoSocket:
			sock = rec
		case xsoTCPCB:
			tcpcb = rec
		}
		step := roundup64(rlen)
		if step <= 0 {
			break
		}
		off += step
	}
	flush()
	return results, nil
}

func isKnownXSOKind(kind uint32) bool {
	switch kind {
	case xsoSocket, xsoRcvBuf, xsoSndBuf, xsoStats, xsoInPCB, xsoTCPCB:
		return true
	default:
		return false
	}
}

func clearKAMEScope(addr *[16]byte) {
	// XNU embeds link-local interface index in bytes 2..3 for fe80::/10.
	if addr[0] == 0xfe && (addr[1]&0xc0) == 0x80 {
		addr[2] = 0
		addr[3] = 0
	}
}
