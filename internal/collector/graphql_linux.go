package collector

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"syscall"
)

var errUnraidAPILocal = errors.New("unraid API local transport or credential unavailable")

func readUnraidAPIKey(dir string) ([]byte, error) {
	directory, err := openStorageMetadata(dir)
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	info, err := directory.Stat()
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return nil, errUnraidAPILocal
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	uid := uint32(os.Geteuid())
	if !ok || stat.Uid != uid {
		return nil, errUnraidAPILocal
	}
	fd, err := syscall.Openat(int(directory.Fd()), unraidAPIKeyFile,
		syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), unraidAPIKeyFile)
	defer file.Close()
	if err := syscall.Fstat(fd, stat); err != nil {
		return nil, errUnraidAPILocal
	}
	const maxKeyFile = maxAPIKeyBytes + 2 // Optional CRLF.
	if stat.Uid != uid || stat.Mode&syscall.S_IFMT != syscall.S_IFREG || stat.Mode&0077 != 0 || stat.Size > maxKeyFile {
		return nil, errUnraidAPILocal
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxKeyFile+1))
	if err != nil || len(raw) > maxKeyFile {
		clear(raw)
		return nil, errUnraidAPILocal
	}
	return raw, nil
}

func newUnraidGraphQLClient() (*http.Client, func()) {
	return unraidGraphQLClientForSocket(unraidAPISocket)
}

func unraidGraphQLClientForSocket(socket string) (*http.Client, func()) {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if network != "tcp" || address != "localhost:80" {
				return nil, errUnraidAPILocal
			}
			// Validate the installed local socket before connecting. Check
			// peer identity after the connect to fence socket replacement.
			info, err := os.Lstat(socket)
			if err != nil || info.Mode()&os.ModeSocket == 0 {
				return nil, errUnraidAPILocal
			}
			uid := uint32(os.Geteuid())
			stat, ok := info.Sys().(*syscall.Stat_t)
			if !ok || stat.Uid != uid {
				return nil, errUnraidAPILocal
			}
			conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
			if err != nil {
				return nil, errUnraidAPILocal
			}
			channel, err := conn.(*net.UnixConn).SyscallConn()
			if err != nil {
				conn.Close()
				return nil, errUnraidAPILocal
			}
			var matched bool
			err = channel.Control(func(fd uintptr) {
				peer, err := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
				matched = err == nil && peer != nil && peer.Uid == uid
			})
			if err != nil || !matched {
				conn.Close()
				return nil, errUnraidAPILocal
			}
			return conn, nil
		},
		DisableCompression:     true,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 16 << 10,
		ResponseHeaderTimeout:  unraidAPITimeout,
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   unraidAPITimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return client, transport.CloseIdleConnections
}
