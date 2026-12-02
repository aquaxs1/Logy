//go:build !windows

package netmon

import (
	"bufio"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const supported = true

var tcpStates = map[string]string{
	"01": "ESTABLISHED", "02": "SYN_SENT", "03": "SYN_RECV", "04": "FIN_WAIT1", "05": "FIN_WAIT2",
	"06": "TIME_WAIT", "07": "CLOSE", "08": "CLOSE_WAIT", "09": "LAST_ACK", "0A": "LISTEN", "0B": "CLOSING",
}

func snapshot() ([]rawConn, error) {
	inodes := socketOwners()
	var out []rawConn
	for _, proto := range []string{"tcp", "tcp6", "udp", "udp6"} {
		f, err := os.Open("/proc/net/" + proto)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Scan() // header
		for sc.Scan() {
			fl := strings.Fields(sc.Text())
			if len(fl) < 10 {
				continue
			}
			lip, lport := parseAddr(fl[1])
			rip, rport := parseAddr(fl[2])
			st := tcpStates[fl[3]]
			if strings.HasPrefix(proto, "udp") {
				st = "OFFEN"
				if rport == 0 {
					rip = nil
				}
			}
			out = append(out, rawConn{Proto: proto, Local: lip, LPort: lport, Remote: rip, RPort: rport, State: st, PID: inodes[fl[9]]})
		}
		f.Close()
	}
	return out, nil
}

// parseAddr decodes "0100007F:1F90" (little-endian 32-bit words).
func parseAddr(s string) (net.IP, int) {
	host, port, ok := strings.Cut(s, ":")
	if !ok {
		return nil, 0
	}
	p, _ := strconv.ParseUint(port, 16, 16)
	b, err := hex.DecodeString(host)
	if err != nil {
		return nil, int(p)
	}
	ip := make(net.IP, len(b))
	for i := 0; i+4 <= len(b); i += 4 {
		ip[i], ip[i+1], ip[i+2], ip[i+3] = b[i+3], b[i+2], b[i+1], b[i]
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	return ip, int(p)
}

// socketOwners maps socket inodes to process ids (only own processes are readable).
func socketOwners() map[string]int {
	out := map[string]int{}
	dirs, _ := os.ReadDir("/proc")
	for _, d := range dirs {
		pid, err := strconv.Atoi(d.Name())
		if err != nil {
			continue
		}
		fds, err := os.ReadDir(filepath.Join("/proc", d.Name(), "fd"))
		if err != nil {
			continue
		}
		for _, fd := range fds {
			t, err := os.Readlink(filepath.Join("/proc", d.Name(), "fd", fd.Name()))
			if err == nil && strings.HasPrefix(t, "socket:[") {
				out[strings.TrimSuffix(strings.TrimPrefix(t, "socket:["), "]")] = pid
			}
		}
	}
	return out
}

func processExe(pid int) string {
	e, _ := os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "exe"))
	return e
}

func interfaceCounters() (rx, tx uint64, err error) {
	f, err := os.Open("/proc/net/dev")
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	found := false
	for sc.Scan() {
		name, rest, ok := strings.Cut(sc.Text(), ":")
		if !ok || strings.TrimSpace(name) == "lo" {
			continue
		}
		fl := strings.Fields(rest)
		if len(fl) < 9 {
			continue
		}
		r, _ := strconv.ParseUint(fl[0], 10, 64)
		t, _ := strconv.ParseUint(fl[8], 10, 64)
		rx += r
		tx += t
		found = true
	}
	if !found {
		return 0, 0, errors.New("keine Netzwerkschnittstellen")
	}
	return rx, tx, nil
}
