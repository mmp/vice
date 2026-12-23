// cmd/swimrecord/main.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

//go:build linux || darwin

// swimrecord records every message from the FAA SWIM feeds that we
// subscribe to through SCDS (the SWIM Cloud Distribution Service), so that
// the raw data can be studied offline.
//
// Each SCDS subscription is a Solace queue. A feed is defined by environment
// variables, where NAME is any name for it (SFDPS, STDDS, TFMS, ...):
//
//	SWIM_NAME_QUEUE   the queue name from the SCDS portal (required)
//	SWIM_NAME_HOST    the broker URL, e.g. tcps://ems2.swim.faa.gov:55443
//	SWIM_NAME_VPN     the message VPN, e.g. FDPS
//	SWIM_NAME_USER    the connection user name
//	SWIM_NAME_PASS    the connection password
//	SWIM_NAME_FLOWS   the number of receivers bound to the queue (default 8)
//
// SWIM_HOST, SWIM_USER and SWIM_PASS give values for feeds that do not
// set their own. A queue delivers each message to exactly one receiver, so
// several receivers drain it in parallel; one Solace session cannot keep up
// with the busier feeds. Never run two recorders on one queue: they split
// the messages between them.
//
// Messages are written to <out>/<name>/<start time>.swim.zst, one file per
// feed per UTC hour, each named for its first message. A file is a zstd
// stream of records. A record is a line of JSON (recordHeader) followed by
// header.len bytes of message payload and a newline.
//
// Usage:
//
//	swimrecord [-out dir] [-duration 1h] [-minfree 2]
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/klauspost/compress/zstd"
	"solace.dev/go/messaging"
	"solace.dev/go/messaging/pkg/solace"
	"solace.dev/go/messaging/pkg/solace/config"
	"solace.dev/go/messaging/pkg/solace/message"
	"solace.dev/go/messaging/pkg/solace/message/sdt"
	"solace.dev/go/messaging/pkg/solace/resource"
)

func main() {
	home, _ := os.UserHomeDir()
	out := flag.String("out", filepath.Join(home, "swim-firehose"), "`directory` to write recordings to")
	duration := flag.Duration("duration", time.Hour, "how long to record; 0 records until interrupted")
	minFreeGB := flag.Float64("minfree", 2, "stop recording when the output disk has fewer than this many `GB` free")
	caBundle := flag.String("cabundle", "", "PEM `file` of trusted root certificates (default: the system bundle)")
	flag.Parse()

	feeds, err := feedsFromEnvironment()
	if err != nil {
		log.Fatal(err)
	}
	if len(feeds) == 0 {
		log.Fatal("no feeds: set SWIM_<NAME>_QUEUE and the other SWIM_<NAME>_* variables")
	}

	trustStore, err := makeTrustStore(*caBundle)
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(trustStore)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *duration)
		defer cancel()
	}

	if err := record(ctx, feeds, *out, trustStore, uint64(*minFreeGB*(1<<30))); err != nil {
		log.Fatal(err)
	}
}

// feedConfig is the connection to one SCDS subscription.
type feedConfig struct {
	Name     string
	Host     string
	VPN      string
	User     string
	Password string
	Queue    string
	Flows    int
}

func feedsFromEnvironment() ([]feedConfig, error) {
	var feeds []feedConfig
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		name, ok := strings.CutPrefix(key, "SWIM_")
		if !ok {
			continue
		}
		if name, ok = strings.CutSuffix(name, "_QUEUE"); !ok || name == "" {
			continue
		}

		var missing []string
		get := func(field string) string {
			if v := os.Getenv("SWIM_" + name + "_" + field); v != "" {
				return v
			}
			if v := os.Getenv("SWIM_" + field); v != "" {
				return v
			}
			missing = append(missing, "SWIM_"+name+"_"+field)
			return ""
		}
		f := feedConfig{
			Name:     name,
			Host:     get("HOST"),
			VPN:      get("VPN"),
			User:     get("USER"),
			Password: get("PASS"),
			Queue:    os.Getenv(key),
			Flows:    8,
		}
		if len(missing) > 0 {
			return nil, fmt.Errorf("feed %s: %s not set", name, strings.Join(missing, ", "))
		}
		if s := os.Getenv("SWIM_" + name + "_FLOWS"); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < 1 {
				return nil, fmt.Errorf("SWIM_%s_FLOWS: %q is not a positive integer", name, s)
			}
			f.Flows = n
		}
		feeds = append(feeds, f)
	}
	slices.SortFunc(feeds, func(a, b feedConfig) int { return cmp.Compare(a.Name, b.Name) })
	return feeds, nil
}

// makeTrustStore returns a temporary directory holding the CA bundle, since
// the Solace client takes a directory of certificates rather than a file.
func makeTrustStore(bundle string) (string, error) {
	if bundle == "" {
		for _, path := range []string{"/etc/ssl/cert.pem", "/etc/ssl/certs/ca-certificates.crt"} {
			if _, err := os.Stat(path); err == nil {
				bundle = path
				break
			}
		}
		if bundle == "" {
			return "", errors.New("no system CA bundle found; use -cabundle")
		}
	}
	pem, err := os.ReadFile(bundle)
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "swimrecord-ca")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "ca.pem"), pem, 0o644); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

func record(ctx context.Context, feeds []feedConfig, out, trustStore string, minFree uint64) error {
	var writers sync.WaitGroup
	var flows []*flow
	var queues []chan swimMessage
	stopFlows := func() {
		for _, f := range flows {
			f.stop()
		}
		for _, q := range queues {
			close(q)
		}
		writers.Wait()
	}

	// Try every feed before giving up, so that one run reports every
	// misconfigured feed.
	var errs []error
	for _, fc := range feeds {
		// The buffer absorbs disk stalls without holding up acknowledgements.
		q := make(chan swimMessage, 65536)
		queues = append(queues, q)
		dir := filepath.Join(out, strings.ToLower(fc.Name))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			stopFlows()
			return err
		}
		writers.Go(func() { writeFeed(fc.Name, dir, q) })

		started := true
		for i := range fc.Flows {
			f, err := startFlow(fc, i, trustStore, q)
			if err != nil {
				log.Printf("%s flow %d: %v", fc.Name, i, err)
				errs = append(errs, fmt.Errorf("%s: %w", fc.Name, err))
				started = false
				break
			}
			flows = append(flows, f)
		}
		if started {
			log.Printf("%s: %d flows on %s", fc.Name, fc.Flows, fc.Queue)
		}
	}
	if len(errs) > 0 {
		stopFlows()
		return errors.Join(errs...)
	}

	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case <-ticker.C:
			free, err := freeBytes(out)
			if err != nil {
				log.Printf("%s: %v", out, err)
			} else if free < minFree {
				log.Printf("%s: %.1f GB free, stopping", out, float64(free)/(1<<30))
				break loop
			}
		}
	}

	log.Printf("stopping")
	stopFlows()
	return nil
}

func freeBytes(dir string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}

// flow is one Solace session with one receiver bound to a feed's queue.
type flow struct {
	name     string
	service  solace.MessagingService
	receiver solace.PersistentMessageReceiver
}

func startFlow(fc feedConfig, index int, trustStore string, q chan<- swimMessage) (*flow, error) {
	f := &flow{name: fmt.Sprintf("%s/%d", fc.Name, index)}

	var err error
	f.service, err = messaging.NewMessagingServiceBuilder().
		FromConfigurationProvider(config.ServicePropertyMap{
			config.TransportLayerPropertyHost:                  fc.Host,
			config.ServicePropertyVPNName:                      fc.VPN,
			config.TransportLayerPropertySocketInputBufferSize: 4 << 20,
		}).
		WithAuthenticationStrategy(config.BasicUserNamePasswordAuthentication(fc.User, fc.Password)).
		WithTransportSecurityStrategy(config.NewTransportSecurityStrategy().
			WithCertificateValidation(false, true, trustStore, "")).
		// SCDS only accepts compressed connections.
		WithMessageCompression(1).
		WithConnectionRetryStrategy(config.RetryStrategyParameterizedRetry(3, 5*time.Second)).
		WithReconnectionRetryStrategy(config.RetryStrategyForeverRetryWithInterval(5 * time.Second)).
		Build()
	if err != nil {
		return nil, err
	}
	f.service.AddReconnectionAttemptListener(func(e solace.ServiceEvent) {
		log.Printf("%s: reconnecting: %s %v", f.name, e.GetMessage(), e.GetCause())
	})
	f.service.AddReconnectionListener(func(e solace.ServiceEvent) {
		log.Printf("%s: reconnected", f.name)
	})
	f.service.AddServiceInterruptionListener(func(e solace.ServiceEvent) {
		log.Printf("%s: connection lost: %s %v", f.name, e.GetMessage(), e.GetCause())
	})
	if err := f.service.Connect(); err != nil {
		return nil, err
	}

	f.receiver, err = f.service.CreatePersistentMessageReceiverBuilder().
		WithMessageAutoAcknowledgement().
		Build(resource.QueueDurableNonExclusive(fc.Queue))
	if err != nil {
		f.service.Disconnect()
		return nil, err
	}
	f.receiver.SetTerminationNotificationListener(func(e solace.TerminationEvent) {
		log.Printf("%s: receiver terminated: %s %v", f.name, e.GetMessage(), e.GetCause())
	})
	if err := f.receiver.Start(); err != nil {
		f.service.Disconnect()
		return nil, err
	}
	if err := f.receiver.ReceiveAsync(func(m message.InboundMessage) { q <- copyMessage(m) }); err != nil {
		f.stop()
		return nil, err
	}
	return f, nil
}

func (f *flow) stop() {
	if err := f.receiver.Terminate(5 * time.Second); err != nil {
		log.Printf("%s: %v", f.name, err)
	}
	if err := f.service.Disconnect(); err != nil {
		log.Printf("%s: %v", f.name, err)
	}
}

// recordHeader holds everything about a message other than its payload.
type recordHeader struct {
	Received               time.Time `json:"recv"`
	Destination            string    `json:"dest,omitempty"`
	SenderTime             time.Time `json:"sender_time,omitzero"`
	BrokerTime             time.Time `json:"broker_time,omitzero"`
	SequenceNumber         int64     `json:"seq,omitempty"`
	ApplicationMessageID   string    `json:"app_msg_id,omitempty"`
	ApplicationMessageType string    `json:"app_msg_type,omitempty"`
	CorrelationID          string    `json:"correlation_id,omitempty"`
	ContentType            string    `json:"content_type,omitempty"`
	ContentEncoding        string    `json:"content_encoding,omitempty"`
	Redelivered            bool      `json:"redelivered,omitempty"`
	// Discarded is set when the broker or the client dropped messages before this one.
	Discarded  bool    `json:"discarded,omitempty"`
	Properties sdt.Map `json:"props,omitempty"`
	// PayloadKind is "string" for an SDT string payload (a JMS text message)
	// or "bytes" for anything else.
	PayloadKind string `json:"kind"`
	Length      int    `json:"len"`
}

type swimMessage struct {
	header  recordHeader
	payload []byte
}

// copyMessage copies out of m everything that we record, since m is only
// valid during the receive callback.
func copyMessage(m message.InboundMessage) swimMessage {
	h := recordHeader{
		Received:    time.Now().UTC(),
		Destination: m.GetDestinationName(),
		Redelivered: m.IsRedelivered(),
		Properties:  m.GetProperties(),
	}
	if t, ok := m.GetSenderTimestamp(); ok {
		h.SenderTime = t.UTC()
	}
	if t, ok := m.GetTimeStamp(); ok {
		h.BrokerTime = t.UTC()
	}
	if n, ok := m.GetSequenceNumber(); ok {
		h.SequenceNumber = n
	}
	h.ApplicationMessageID, _ = m.GetApplicationMessageID()
	h.ApplicationMessageType, _ = m.GetApplicationMessageType()
	h.CorrelationID, _ = m.GetCorrelationID()
	h.ContentType, _ = m.GetHTTPContentType()
	h.ContentEncoding, _ = m.GetHTTPContentEncoding()
	d := m.GetMessageDiscardNotification()
	h.Discarded = d.HasBrokerDiscardIndication() || d.HasInternalDiscardIndication()

	var payload []byte
	if s, ok := m.GetPayloadAsString(); ok {
		h.PayloadKind = "string"
		payload = []byte(s)
	} else {
		h.PayloadKind = "bytes"
		b, _ := m.GetPayloadAsBytes()
		payload = slices.Clone(b)
	}
	h.Length = len(payload)
	return swimMessage{header: h, payload: payload}
}

// writeFeed writes the messages from q until q is closed, and logs the
// feed's statistics each minute.
func writeFeed(name, dir string, q <-chan swimMessage) {
	w := hourlyWriter{dir: dir}
	defer func() {
		if err := w.close(); err != nil {
			log.Printf("%s: %v", name, err)
		}
	}()

	var st feedStats
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case m, ok := <-q:
			if !ok {
				st.log(name, len(q), w.written.Load())
				return
			}
			if err := w.write(m); err != nil {
				// Losing the disk loses everything that follows, so stop loudly.
				log.Fatalf("%s: %v", name, err)
			}
			st.add(m.header)
		case <-ticker.C:
			st.log(name, len(q), w.written.Load())
			st = feedStats{}
		}
	}
}

type feedStats struct {
	start      time.Time
	messages   int
	bytes      int64
	discarded  int
	lagSamples int
	lagSum     time.Duration
	lagMax     time.Duration
}

func (s *feedStats) add(h recordHeader) {
	if s.start.IsZero() {
		s.start = h.Received
	}
	s.messages++
	s.bytes += int64(h.Length)
	if h.Discarded {
		s.discarded++
	}
	if !h.SenderTime.IsZero() {
		lag := h.Received.Sub(h.SenderTime)
		s.lagSamples++
		s.lagSum += lag
		s.lagMax = max(s.lagMax, lag)
	}
}

func (s *feedStats) log(name string, backlog int, written int64) {
	secs := max(time.Since(s.start).Seconds(), 1)
	msg := fmt.Sprintf("%s: %d msgs (%.1f/s), %.2f MB/s payload, %d discard flags, backlog %d, %.1f MB compressed total",
		name, s.messages, float64(s.messages)/secs, float64(s.bytes)/secs/(1<<20), s.discarded, backlog,
		float64(written)/(1<<20))
	if s.lagSamples > 0 {
		msg += fmt.Sprintf(", sender lag avg %s max %s", (s.lagSum / time.Duration(s.lagSamples)).Round(time.Millisecond),
			s.lagMax.Round(time.Millisecond))
	}
	log.Print(msg)
}

// hourlyWriter writes records to a new file each UTC hour.
type hourlyWriter struct {
	dir     string
	hour    time.Time
	file    *os.File
	zw      *zstd.Encoder
	written atomic.Int64 // compressed bytes written to all files, by the encoder's goroutines
}

func (w *hourlyWriter) write(m swimMessage) error {
	if hour := m.header.Received.Truncate(time.Hour); w.zw == nil || !hour.Equal(w.hour) {
		if err := w.close(); err != nil {
			return err
		}
		if err := w.open(m.header.Received); err != nil {
			return err
		}
		w.hour = hour
	}

	header, err := json.Marshal(m.header)
	if err != nil {
		return err
	}
	header = append(header, '\n')
	for _, b := range [][]byte{header, m.payload, {'\n'}} {
		if _, err := w.zw.Write(b); err != nil {
			return err
		}
	}
	return nil
}

func (w *hourlyWriter) open(t time.Time) error {
	path := filepath.Join(w.dir, t.Format("2006-01-02T15-04-05Z")+".swim.zst")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	zw, err := zstd.NewWriter(countingWriter{w: f, n: &w.written})
	if err != nil {
		f.Close()
		return err
	}
	w.file, w.zw = f, zw
	return nil
}

func (w *hourlyWriter) close() error {
	if w.zw == nil {
		return nil
	}
	err := errors.Join(w.zw.Close(), w.file.Close())
	w.file, w.zw = nil, nil
	return err
}

type countingWriter struct {
	w io.Writer
	n *atomic.Int64
}

func (c countingWriter) Write(b []byte) (int, error) {
	n, err := c.w.Write(b)
	c.n.Add(int64(n))
	return n, err
}
