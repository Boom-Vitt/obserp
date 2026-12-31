package networkcollector

import (
	"encoding/binary"
	"net/netip"
)

const mibTCPStateEstab = 5

func appendWindowsTCP4Table(raw []byte, lookup func(pid int) (string, bool), report *Report, seen map[string]struct{}) error {
	if len(raw) < 4 {
		return errSnapshot
	}
	count := int(binary.LittleEndian.Uint32(raw[0:4]))
	const rowSize = 24
	if count < 0 || 4+count*rowSize > len(raw) {
		return errSnapshot
	}
	for i := range count {
		row := raw[4+i*rowSize : 4+(i+1)*rowSize]
		if binary.LittleEndian.Uint32(row[0:4]) != mibTCPStateEstab {
			continue
		}
		pid := int(binary.LittleEndian.Uint32(row[20:24]))
		if pid <= 0 {
			continue
		}
		procName, owned := lookup(pid)
		if !owned {
			continue
		}
		laddr := netip.AddrFrom4([4]byte(row[4:8]))
		lport := binary.BigEndian.Uint16(row[8:10])
		raddr := netip.AddrFrom4([4]byte(row[12:16]))
		rport := binary.BigEndian.Uint16(row[16:18])
		addObservation(report, seen, laddr, lport, raddr, rport, pid, procName)
	}
	return nil
}

func appendWindowsTCP6Table(raw []byte, lookup func(pid int) (string, bool), report *Report, seen map[string]struct{}) error {
	if len(raw) < 4 {
		return errSnapshot
	}
	count := int(binary.LittleEndian.Uint32(raw[0:4]))
	const rowSize = 56
	if count < 0 || 4+count*rowSize > len(raw) {
		return errSnapshot
	}
	for i := range count {
		row := raw[4+i*rowSize : 4+(i+1)*rowSize]
		if binary.LittleEndian.Uint32(row[48:52]) != mibTCPStateEstab {
			continue
		}
		pid := int(binary.LittleEndian.Uint32(row[52:56]))
		if pid <= 0 {
			continue
		}
		procName, owned := lookup(pid)
		if !owned {
			continue
		}
		laddr := netip.AddrFrom16([16]byte(row[0:16]))
		lport := binary.BigEndian.Uint16(row[20:22])
		raddr := netip.AddrFrom16([16]byte(row[24:40]))
		rport := binary.BigEndian.Uint16(row[44:46])
		addObservation(report, seen, laddr, lport, raddr, rport, pid, procName)
	}
	return nil
}
