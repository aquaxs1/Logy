//go:build windows

package netmon

import (
	"encoding/binary"
	"net"
	"unsafe"

	"golang.org/x/sys/windows"
)

const supported = true

var (
	iphlpapi                = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetExtendedTcpTable = iphlpapi.NewProc("GetExtendedTcpTable")
	procGetExtendedUdpTable = iphlpapi.NewProc("GetExtendedUdpTable")
)

var tcpStates = map[uint32]string{
	1: "CLOSED", 2: "LISTEN", 3: "SYN_SENT", 4: "SYN_RECV", 5: "ESTABLISHED", 6: "FIN_WAIT1",
	7: "FIN_WAIT2", 8: "CLOSE_WAIT", 9: "CLOSING", 10: "LAST_ACK", 11: "TIME_WAIT", 12: "DELETE_TCB",
}

// table calls GetExtendedTcpTable/GetExtendedUdpTable with a growing buffer.
func table(proc *windows.LazyProc, family uint32, class uint32) []byte {
	size := uint32(64 * 1024)
	for i := 0; i < 5; i++ {
		buf := make([]byte, size)
		r, _, _ := proc.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, uintptr(family), uintptr(class), 0)
		if r == 0 {
			return buf[:size]
		}
		if r != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			return nil
		}
		size += 16 * 1024
	}
	return nil
}

func port(dw uint32) int { return int(uint16(dw>>8)&0xff | uint16(dw&0xff)<<8) }

func ip4(dw uint32) net.IP {
	return net.IPv4(byte(dw), byte(dw>>8), byte(dw>>16), byte(dw>>24)).To4()
}

func snapshot() ([]rawConn, error) {
	le := binary.LittleEndian
	var out []rawConn
	const tcpTableOwnerPidAll, udpTableOwnerPid = 5, 1
	if b := table(procGetExtendedTcpTable, windows.AF_INET, tcpTableOwnerPidAll); len(b) >= 4 {
		n := int(le.Uint32(b))
		for i := 0; i < n && 4+(i+1)*24 <= len(b); i++ {
			r := b[4+i*24:]
			out = append(out, rawConn{Proto: "tcp", State: tcpStates[le.Uint32(r)],
				Local: ip4(le.Uint32(r[4:])), LPort: port(le.Uint32(r[8:])),
				Remote: ip4(le.Uint32(r[12:])), RPort: port(le.Uint32(r[16:])), PID: int(le.Uint32(r[20:]))})
		}
	}
	if b := table(procGetExtendedTcpTable, windows.AF_INET6, tcpTableOwnerPidAll); len(b) >= 4 {
		n := int(le.Uint32(b))
		for i := 0; i < n && 4+(i+1)*56 <= len(b); i++ {
			r := b[4+i*56:]
			out = append(out, rawConn{Proto: "tcp6",
				Local: net.IP(append([]byte(nil), r[0:16]...)), LPort: port(le.Uint32(r[20:])),
				Remote: net.IP(append([]byte(nil), r[24:40]...)), RPort: port(le.Uint32(r[44:])),
				State: tcpStates[le.Uint32(r[48:])], PID: int(le.Uint32(r[52:]))})
		}
	}
	if b := table(procGetExtendedUdpTable, windows.AF_INET, udpTableOwnerPid); len(b) >= 4 {
		n := int(le.Uint32(b))
		for i := 0; i < n && 4+(i+1)*12 <= len(b); i++ {
			r := b[4+i*12:]
			out = append(out, rawConn{Proto: "udp", State: "OFFEN", Local: ip4(le.Uint32(r)), LPort: port(le.Uint32(r[4:])), PID: int(le.Uint32(r[8:]))})
		}
	}
	if b := table(procGetExtendedUdpTable, windows.AF_INET6, udpTableOwnerPid); len(b) >= 4 {
		n := int(le.Uint32(b))
		for i := 0; i < n && 4+(i+1)*28 <= len(b); i++ {
			r := b[4+i*28:]
			out = append(out, rawConn{Proto: "udp6", State: "OFFEN", Local: net.IP(append([]byte(nil), r[0:16]...)), LPort: port(le.Uint32(r[20:])), PID: int(le.Uint32(r[24:]))})
		}
	}
	return out, nil
}

func processExe(pid int) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

// interfaceCounters sums the byte counters of all non-loopback interfaces.
func interfaceCounters() (rx, tx uint64, err error) {
	size := uint32(32 * 1024)
	var buf []byte
	for i := 0; i < 4; i++ {
		buf = make([]byte, size)
		err = windows.GetAdaptersAddresses(windows.AF_UNSPEC, 0, 0, (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])), &size)
		if err != windows.ERROR_BUFFER_OVERFLOW {
			break
		}
	}
	if err != nil {
		return 0, 0, err
	}
	for a := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); a != nil; a = a.Next {
		if a.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK || a.OperStatus != windows.IfOperStatusUp {
			continue
		}
		row := windows.MibIfRow2{InterfaceIndex: a.IfIndex}
		if a.IfIndex == 0 {
			row.InterfaceIndex = a.Ipv6IfIndex
		}
		if windows.GetIfEntry2Ex(windows.MibIfEntryNormal, &row) != nil {
			continue
		}
		rx += row.InOctets
		tx += row.OutOctets
	}
	return rx, tx, nil
}
