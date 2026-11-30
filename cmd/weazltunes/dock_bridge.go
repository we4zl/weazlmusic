package main

import (
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"weazltunes.local/web/internal/server"
)

// The bridge runs inside the service container under the same UID as the
// private listener. HTTP headers, including the pairing key, stay on stdin.
func dockBridge() error {
	path := filepath.Join(server.Env("DATA_DIR", "./data"), "recordings", "dock.sock")
	conn, err := net.DialTimeout("unix", path, 5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err = fmt.Fprintln(os.Stdout, "WEAZL-DOCK/1"); err != nil {
		return err
	}
	go func() {
		_, _ = io.Copy(conn, os.Stdin)
		_ = conn.(*net.UnixConn).CloseWrite()
	}()
	_, err = io.Copy(os.Stdout, conn)
	return err
}
