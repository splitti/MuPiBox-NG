package server

// Ask the kernel for exactly one socket (NETLINK_SOCK_DIAG, as `ss` does).
// Reading /proc/net/tcp instead walks every socket for every new connection.

import (
	"encoding/binary"
	"errors"
	"net"
	"syscall"
)

const (
	sockDiagByFamily = 20
	sockDiagRequest  = 56
)

// diagSocketOwner returns the state and user of the socket with these local and
// remote ends. found is false if the kernel knows no such socket; err means the
// kernel could not be asked.
func diagSocketOwner(local, remote *net.TCPAddr) (state uint8, uid int, found bool, err error) {
	family, from, to := uint8(syscall.AF_INET), local.IP.To4(), remote.IP.To4()
	if from == nil || to == nil {
		family, from, to = syscall.AF_INET6, local.IP.To16(), remote.IP.To16()
	}
	request := make([]byte, syscall.NLMSG_HDRLEN+sockDiagRequest)
	binary.NativeEndian.PutUint32(request[0:], uint32(len(request)))
	binary.NativeEndian.PutUint16(request[4:], sockDiagByFamily)
	binary.NativeEndian.PutUint16(request[6:], syscall.NLM_F_REQUEST)
	body := request[syscall.NLMSG_HDRLEN:]
	body[0], body[1] = family, syscall.IPPROTO_TCP
	binary.NativeEndian.PutUint32(body[4:], ^uint32(0)) // any state
	binary.BigEndian.PutUint16(body[8:], uint16(local.Port))
	binary.BigEndian.PutUint16(body[10:], uint16(remote.Port))
	copy(body[12:28], from)
	copy(body[28:44], to)
	binary.NativeEndian.PutUint64(body[48:], ^uint64(0)) // no cookie

	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_DGRAM|syscall.SOCK_CLOEXEC, 4 /* NETLINK_SOCK_DIAG */)
	if err != nil {
		return 0, 0, false, err
	}
	defer syscall.Close(fd)
	if err := syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &syscall.Timeval{Sec: 1}); err != nil {
		return 0, 0, false, err
	}
	if err := syscall.Sendto(fd, request, 0, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err != nil {
		return 0, 0, false, err
	}
	answer := make([]byte, 4096)
	n, _, err := syscall.Recvfrom(fd, answer, 0)
	if err != nil {
		return 0, 0, false, err
	}
	messages, err := syscall.ParseNetlinkMessage(answer[:n])
	if err != nil || len(messages) == 0 {
		return 0, 0, false, errors.New("unreadable socket answer")
	}
	m := messages[0]
	switch {
	case m.Header.Type == syscall.NLMSG_ERROR && len(m.Data) >= 4:
		code := syscall.Errno(-int32(binary.NativeEndian.Uint32(m.Data)))
		if code == syscall.ENOENT {
			// Also the answer if the kernel has no handler for TCP sockets.
			return 0, 0, false, nil
		}
		return 0, 0, false, code
	case m.Header.Type != sockDiagByFamily || len(m.Data) < 72:
		return 0, 0, false, errors.New("unexpected socket answer")
	// A listener can answer for a connection that is gone.
	case binary.BigEndian.Uint16(m.Data[4:]) != uint16(local.Port) || binary.BigEndian.Uint16(m.Data[6:]) != uint16(remote.Port):
		return 0, 0, false, nil
	}
	return m.Data[1], int(binary.NativeEndian.Uint32(m.Data[64:])), true, nil
}
