// util/dial_native.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

//go:build !js

package util

import (
	"context"
	"net"
)

// DialServer connects to the vice server at address, a host and port.
func DialServer(ctx context.Context, address string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "tcp", address)
}
