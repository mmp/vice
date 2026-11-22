// util/rpc.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package util

import (
	"bufio"
	"compress/flate"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/rpc"
	"os"
	"reflect"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mmp/vice/log"

	"github.com/vmihailenco/msgpack/v5"
)

///////////////////////////////////////////////////////////////////////////
// RPC/Networking stuff

type mpServerCodec struct {
	rwc    io.ReadWriteCloser
	dec    *msgpack.Decoder
	enc    *msgpack.Encoder
	encBuf *bufio.Writer
	lg     *log.Logger
	closed bool
}

func (c *mpServerCodec) ReadRequestHeader(r *rpc.Request) error {
	return c.dec.Decode(r)
}

func (c *mpServerCodec) ReadRequestBody(body any) error {
	if body == nil {
		return nil
	}
	return c.dec.Decode(body)
}

func (c *mpServerCodec) WriteResponse(r *rpc.Response, body any) (err error) {
	// net/rpc encodes the reply after the service method has returned and
	// dropped whatever locks it held, so a reply that still aliases live
	// state can panic here as msgpack walks it. That happens on a net/rpc
	// goroutine, past the reach of the method's CatchAndReportCrash, and
	// would otherwise take the process down without naming the RPC.
	defer func() {
		if p := recover(); p != nil {
			c.lg.Errorf("rpc: panic encoding %s reply of type %T: %v\n%s",
				r.ServiceMethod, body, p, debug.Stack())
			err = fmt.Errorf("rpc: panic encoding %s reply: %v", r.ServiceMethod, p)
		}
		if err != nil {
			// However the reply died, it was half written and the stream's
			// framing is gone; close the connection rather than serve the
			// client garbage from here on.
			_ = c.Close()
		}
	}()

	if err = c.enc.Encode(r); err != nil {
		return
	}
	if err = c.enc.Encode(body); err != nil {
		c.lg.Errorf("rpc: error encoding body: %v", err)
		return
	}
	return c.encBuf.Flush()
}

func (c *mpServerCodec) Close() error {
	if c.closed {
		// Only call c.rwc.Close once; otherwise the semantics are undefined.
		return nil
	}
	c.closed = true
	return c.rwc.Close()
}

func MakeMessagepackServerCodec(conn io.ReadWriteCloser, lg *log.Logger) rpc.ServerCodec {
	buf := bufio.NewWriter(conn)
	return &mpServerCodec{
		rwc:    conn,
		dec:    msgpack.NewDecoder(conn),
		enc:    msgpack.NewEncoder(buf),
		lg:     lg,
		encBuf: buf,
	}
}

type LoggingServerCodec struct {
	rpc.ServerCodec
	lg    *log.Logger
	label string
}

func MakeLoggingServerCodec(label string, c rpc.ServerCodec, lg *log.Logger) *LoggingServerCodec {
	return &LoggingServerCodec{ServerCodec: c, lg: lg, label: label}
}

func (c *LoggingServerCodec) ReadRequestHeader(r *rpc.Request) error {
	err := c.ServerCodec.ReadRequestHeader(r)
	c.lg.Debug("server: got rpc request", slog.String("label", c.label),
		slog.String("service_method", r.ServiceMethod), slog.Any("error", err))
	return err
}

func (c *LoggingServerCodec) ReadRequestBody(body any) error {
	if err := c.ServerCodec.ReadRequestBody(body); err != nil {
		return err
	}

	// Super hacky: if the body is a pointer to a struct with a string-valued ClientIP field, then we
	// set it here based on the LoggingServerCodec's label, which in turn is set to be the IP/port of
	// the caller. This seems to be the least-gross way to pipe that information back to the caller
	// for logging.
	val := reflect.ValueOf(body)
	if val.Kind() == reflect.Pointer && val.Elem().Kind() == reflect.Struct {
		structVal := val.Elem()
		clientIPField := structVal.FieldByName("ClientIP")

		// If the struct has a ClientIP string field and it's empty, set it
		if clientIPField.IsValid() && clientIPField.Kind() == reflect.String && clientIPField.CanSet() {
			if clientIPField.String() == "" {
				clientIPField.SetString(c.label)
			}
		}
	}

	return nil
}

func (c *LoggingServerCodec) WriteResponse(r *rpc.Response, body any) error {
	c.lg.Debug("server: writing rpc response", slog.String("label", c.label),
		slog.String("service_method", r.ServiceMethod),
		slog.String("type", fmt.Sprintf("%T", body)))
	err := c.ServerCodec.WriteResponse(r, body)
	c.lg.Debug("server: rpc response written", slog.String("label", c.label),
		slog.String("service_method", r.ServiceMethod),
		slog.Any("error", err))
	return err
}

func (c *LoggingServerCodec) Close() error {
	return c.ServerCodec.Close()
}

type mpClientCodec struct {
	rwc    io.ReadWriteCloser
	dec    *msgpack.Decoder
	enc    *msgpack.Encoder
	encBuf *bufio.Writer
}

func (c *mpClientCodec) WriteRequest(r *rpc.Request, body any) (err error) {
	if err = c.enc.Encode(r); err != nil {
		return
	}
	if err = c.enc.Encode(body); err != nil {
		return
	}
	return c.encBuf.Flush()
}

func (c *mpClientCodec) ReadResponseHeader(r *rpc.Response) error {
	return c.dec.Decode(r)
}

func (c *mpClientCodec) ReadResponseBody(body any) error {
	if body == nil {
		return nil
	}
	return c.dec.Decode(body)
}

func (c *mpClientCodec) Close() error {
	return c.rwc.Close()
}

func MakeMessagepackClientCodec(conn io.ReadWriteCloser) rpc.ClientCodec {
	encBuf := bufio.NewWriter(conn)
	return &mpClientCodec{
		rwc:    conn,
		dec:    msgpack.NewDecoder(conn),
		enc:    msgpack.NewEncoder(encBuf),
		encBuf: encBuf,
	}
}

type LoggingClientCodec struct {
	rpc.ClientCodec
	lg    *log.Logger
	label string
}

func MakeLoggingClientCodec(label string, c rpc.ClientCodec, lg *log.Logger) *LoggingClientCodec {
	return &LoggingClientCodec{ClientCodec: c, lg: lg, label: label}
}

func (c *LoggingClientCodec) WriteRequest(r *rpc.Request, v any) error {
	err := c.ClientCodec.WriteRequest(r, v)
	c.lg.Debug("client: rpc request", slog.String("label", c.label),
		slog.String("service_method", r.ServiceMethod),
		slog.Any("error", err))
	return err
}

func (c *LoggingClientCodec) ReadResponseHeader(r *rpc.Response) error {
	err := c.ClientCodec.ReadResponseHeader(r)
	c.lg.Debug("client: rpc response", slog.String("label", c.label),
		slog.String("service_method", r.ServiceMethod),
		slog.Any("error", err))
	return err
}

// CompressedConn compresses what it writes to its connection and
// decompresses what it reads. Close closes just the connection: the flate
// reader and writer are not safe to close while another goroutine uses them,
// as net/rpc's reader goroutine always does, and a peer reading a closed
// connection needs no end-of-stream block.
type CompressedConn struct {
	net.Conn
	r io.ReadCloser
	w *flate.Writer
}

func MakeCompressedConn(c net.Conn) (*CompressedConn, error) {
	cc := &CompressedConn{Conn: c}
	var err error
	cc.r = flate.NewReader(c)
	if cc.w, err = flate.NewWriter(c, 3); err != nil {
		return nil, err
	}
	return cc, nil
}

func (c *CompressedConn) Read(b []byte) (n int, err error) {
	n, err = c.r.Read(b)
	return
}

func (c *CompressedConn) Write(b []byte) (int, error) {
	n, err := c.w.Write(b)
	if err != nil {
		return n, err
	}
	// Write only buffers into the compressor, so a failing connection usually
	// surfaces on Flush() instead.
	return n, c.w.Flush()
}

// TimeoutConn drops a connection whose peer has stopped keeping up. Every read
// arms a fresh idle deadline and every write a fresh write deadline, so the
// connection fails once the peer stops sending or stops draining its socket.
// It reclaims RPC connections that were abandoned without being closed -- a
// client that dropped off the network, or one that discarded its client
// without calling Close and left the socket open -- which net/rpc's ServeCodec
// would otherwise wait on forever.
type TimeoutConn struct {
	net.Conn
	idleTimeout  time.Duration
	writeTimeout time.Duration
}

func MakeTimeoutConn(c net.Conn, idleTimeout, writeTimeout time.Duration) *TimeoutConn {
	return &TimeoutConn{Conn: c, idleTimeout: idleTimeout, writeTimeout: writeTimeout}
}

func (c *TimeoutConn) Read(b []byte) (int, error) {
	if err := c.Conn.SetReadDeadline(time.Now().Add(c.idleTimeout)); err != nil {
		return 0, err
	}
	n, err := c.Conn.Read(b)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		// ServeCodec waits for its in-flight handlers to return before it
		// closes the codec, so a handler stuck writing to this peer would keep
		// the connection alive indefinitely. Drop the socket here instead,
		// which fails that write too.
		c.Conn.Close()
	}
	return n, err
}

func (c *TimeoutConn) Write(b []byte) (int, error) {
	if err := c.Conn.SetWriteDeadline(time.Now().Add(c.writeTimeout)); err != nil {
		return 0, err
	}
	return c.Conn.Write(b)
}

var RXTotal, TXTotal int64

type LoggingConn struct {
	net.Conn
	lg             *log.Logger
	sent, received int64
	start          time.Time
	lastReport     time.Time
	mu             sync.Mutex
}

func MakeLoggingConn(c net.Conn, lg *log.Logger) *LoggingConn {
	return &LoggingConn{
		Conn:       c,
		lg:         lg,
		start:      time.Now(),
		lastReport: time.Now(),
	}
}

func GetLoggedRPCBandwidth() (int64, int64) {
	return atomic.LoadInt64(&RXTotal), atomic.LoadInt64(&TXTotal)
}

func (c *LoggingConn) Read(b []byte) (n int, err error) {
	n, err = c.Conn.Read(b)

	atomic.AddInt64(&c.received, int64(n))
	atomic.AddInt64(&RXTotal, int64(n))
	c.maybeReport()

	return
}

func (c *LoggingConn) Write(b []byte) (n int, err error) {
	n, err = c.Conn.Write(b)

	atomic.AddInt64(&c.sent, int64(n))
	atomic.AddInt64(&TXTotal, int64(n))
	c.maybeReport()

	return
}

func (c *LoggingConn) maybeReport() {
	c.mu.Lock()
	defer c.mu.Unlock()

	if time.Since(c.lastReport) > 1*time.Minute {
		min := time.Since(c.start).Minutes()
		rec, sent := atomic.LoadInt64(&c.received), atomic.LoadInt64(&c.sent)
		c.lg.Info("bandwidth",
			slog.String("address", c.Conn.RemoteAddr().String()),
			slog.Int64("bytes_received", rec),
			slog.Int("bytes_received_per_minute", int(float64(rec)/min)),
			slog.Int64("bytes_transmitted", sent),
			slog.Int("bytes_transmitted_per_minute", int(float64(sent)/min)))
		c.lastReport = time.Now()
	}
}

func IsRPCServerError(err error) bool {
	_, ok := err.(rpc.ServerError)
	return ok || errors.Is(err, rpc.ErrShutdown)
}
