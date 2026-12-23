// cmd/swimscrape/main.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

//go:build linux || darwin

// swimscrape scrapes the FAA SWIM feeds that we subscribe to through SCDS
// (the SWIM Cloud Distribution Service).
//
// Each SCDS subscription is a Solace queue. A feed is defined by environment
// variables, where NAME is one of FDPS, STDDS, TBFM, TFDM, and TFMS:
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
// Each feed gets a new file every 15 minutes, named <feed>/<start time>.swim.
// Package swim describes and decodes the files. They go to the scrape/swim
// folder of the vice-wx bucket, using the service account credentials in
// VICE_GCS_CREDENTIALS, or to a local directory if -out is given.
//
// Messages are held in memory until their file is finished, so a crash loses
// up to 15 minutes of them. An interrupt or SIGTERM saves them first.
//
// http://host:8004/health reports whether the feeds are arriving and being
// saved, and whether the machine can keep up with them. run.sh runs swimscrape together with wxscrape on the scraper machine.
//
// Usage:
//
//	swimscrape [-bucket name] [-prefix path] [-interval 15m] [-duration 1h]
//	swimscrape -out dir [-minfree 2] [-interval 15m] [-duration 1h]
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mmp/vice/swim"
	"solace.dev/go/messaging"
	"solace.dev/go/messaging/pkg/solace"
	"solace.dev/go/messaging/pkg/solace/config"
	"solace.dev/go/messaging/pkg/solace/message"
	"solace.dev/go/messaging/pkg/solace/resource"
)

func main() {
	out := flag.String("out", "", "local `directory` to write files to instead of the bucket")
	minFreeGB := flag.Float64("minfree", 2, "with -out, don't write files when the disk has fewer than this many `GB` free")
	bucket := flag.String("bucket", "vice-wx", "GCS bucket `name` to write files to")
	prefix := flag.String("prefix", "scrape/swim", "`path` in the bucket to write files under")
	interval := flag.Duration("interval", 15*time.Minute, "how much time each file covers")
	duration := flag.Duration("duration", 0, "how long to record; 0 records until interrupted")
	cpuLimit := flag.Float64("cpulimit", 0, "CPU `cores` that the machine can use without slowing down, for the health report; 0 for no limit")
	caBundle := flag.String("cabundle", "", "PEM `file` of trusted root certificates (default: the system bundle)")
	flag.Parse()

	if *interval < time.Second {
		log.Fatalf("-interval %s is too short", *interval)
	}
	feeds, err := feedsFromEnvironment()
	if err != nil {
		log.Fatal(err)
	}
	if len(feeds) == 0 {
		log.Fatal("no feeds: set SWIM_<NAME>_QUEUE and the other SWIM_<NAME>_* variables")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *duration)
		defer cancel()
	}

	var save saveFunc
	if *out != "" {
		log.Printf("writing to %s", *out)
		save = saveToDirectory(*out, uint64(*minFreeGB*(1<<30)))
	} else {
		log.Printf("writing to gs://%s/%s", *bucket, *prefix)
		if save, err = saveToBucket(*bucket, *prefix); err != nil {
			log.Fatal(err)
		}
	}

	// Nearly all of the heap is live until a file is finished, so the default
	// of letting it double before collecting garbage is expensive.
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(50)
	}

	if err := record(ctx, feeds, save, *interval, *cpuLimit, *caBundle); err != nil {
		log.Fatal(err)
	}
}

// feedConfig is the connection to one SCDS subscription.
type feedConfig struct {
	Feed     *swim.Feed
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

		feed, ok := swim.FeedByName(name)
		if !ok {
			return nil, fmt.Errorf("%s: unknown feed %q; the feeds are %s", key, name, strings.Join(swim.FeedNames(), ", "))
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
			Feed:     feed,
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
	slices.SortFunc(feeds, func(a, b feedConfig) int { return cmp.Compare(a.Feed.Name, b.Feed.Name) })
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
	dir, err := os.MkdirTemp("", "swimscrape-ca")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "ca.pem"), pem, 0o644); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// record records the feeds until ctx is done, and then saves what it has.
func record(ctx context.Context, feeds []feedConfig, save saveFunc, interval time.Duration, cpuLimit float64, caBundle string) error {
	trustStore, err := makeTrustStore(caBundle)
	if err != nil {
		return err
	}
	defer os.RemoveAll(trustStore)

	var recorded []*swim.Feed
	for _, fc := range feeds {
		recorded = append(recorded, fc.Feed)
	}
	r := startRecorder(recorded, save, interval, cpuLimit)
	if err := serveHTTP(r); err != nil {
		return errors.Join(err, r.stop())
	}

	var flows sync.WaitGroup
	for i, fc := range feeds {
		log.Printf("%s: starting %d flows on %s", fc.Feed.Name, fc.Flows, fc.Queue)
		for j := range fc.Flows {
			name := fmt.Sprintf("%s/%d", fc.Feed.Name, j)
			flows.Go(func() {
				keepReceiving(ctx, name, r.feeds[i], func() (*flow, error) {
					return startFlow(fc, name, trustStore, r.feeds[i].add)
				})
			})
		}
	}
	flows.Wait()
	return r.stop()
}

// keepReceiving keeps a flow running until ctx is done. The Solace library
// reconnects flows that lose their connection, but not ones that the broker
// ends, and those need a new flow.
func keepReceiving(ctx context.Context, name string, feed *feedRecorder, start func() (*flow, error)) {
	for {
		if f, err := start(); err != nil {
			log.Printf("%s: %v", name, err)
		} else {
			feed.addFlows(1)
			select {
			case <-ctx.Done():
			case <-f.ended:
			}
			feed.addFlows(-1)
			f.stop()
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(flowRestartDelay):
		}
	}
}

const (
	flowRestartDelay = 30 * time.Second
	// connectTimeout limits how long stopping can be held up by a flow that is starting.
	connectTimeout = 10 * time.Second
)

// flow is one Solace session with one receiver bound to a feed's queue.
type flow struct {
	ended <-chan struct{} // receives when the receiver ended by itself
	stop  func()
}

func startFlow(fc feedConfig, name, trustStore string, add func(receivedMessage)) (*flow, error) {
	service, err := messaging.NewMessagingServiceBuilder().
		FromConfigurationProvider(config.ServicePropertyMap{
			config.TransportLayerPropertyHost:                      fc.Host,
			config.ServicePropertyVPNName:                          fc.VPN,
			config.TransportLayerPropertySocketInputBufferSize:     4 << 20,
			config.TransportLayerPropertyConnectionAttemptsTimeout: connectTimeout,
		}).
		WithAuthenticationStrategy(config.BasicUserNamePasswordAuthentication(fc.User, fc.Password)).
		WithTransportSecurityStrategy(config.NewTransportSecurityStrategy().
			WithCertificateValidation(false, true, trustStore, "")).
		// SCDS only accepts compressed connections.
		WithMessageCompression(1).
		WithConnectionRetryStrategy(config.RetryStrategyNeverRetry()).
		WithReconnectionRetryStrategy(config.RetryStrategyForeverRetryWithInterval(5 * time.Second)).
		Build()
	if err != nil {
		return nil, err
	}
	service.AddReconnectionAttemptListener(func(e solace.ServiceEvent) {
		log.Printf("%s: reconnecting: %s %v", name, e.GetMessage(), e.GetCause())
	})
	service.AddReconnectionListener(func(e solace.ServiceEvent) {
		log.Printf("%s: reconnected", name)
	})
	service.AddServiceInterruptionListener(func(e solace.ServiceEvent) {
		log.Printf("%s: connection lost: %s %v", name, e.GetMessage(), e.GetCause())
	})

	// Disconnecting also frees the session, even if it never connected.
	disconnect := func() {
		if err := service.Disconnect(); err != nil {
			log.Printf("%s: %v", name, err)
		}
	}
	if err := service.Connect(); err != nil {
		disconnect()
		return nil, err
	}

	receiver, err := service.CreatePersistentMessageReceiverBuilder().
		WithMessageAutoAcknowledgement().
		Build(resource.QueueDurableNonExclusive(fc.Queue))
	if err != nil {
		disconnect()
		return nil, err
	}
	ended := make(chan struct{}, 1)
	receiver.SetTerminationNotificationListener(func(e solace.TerminationEvent) {
		log.Printf("%s: receiver ended: %s %v", name, e.GetMessage(), e.GetCause())
		select {
		case ended <- struct{}{}:
		default:
		}
	})
	stop := func() {
		if err := receiver.Terminate(5 * time.Second); err != nil {
			log.Printf("%s: %v", name, err)
		}
		disconnect()
	}
	if err := receiver.Start(); err != nil {
		disconnect()
		return nil, err
	}
	// When add blocks, the messages that follow wait in the queue at the broker.
	if err := receiver.ReceiveAsync(func(m message.InboundMessage) { add(copyMessage(m)) }); err != nil {
		stop()
		return nil, err
	}
	return &flow{ended: ended, stop: stop}, nil
}

// copyMessage copies out of m everything that we record, since m is only
// valid during the receive callback.
func copyMessage(m message.InboundMessage) receivedMessage {
	d := m.GetMessageDiscardNotification()
	r := receivedMessage{
		Message:   swim.Message{Destination: m.GetDestinationName()},
		received:  time.Now(),
		discarded: d.HasBrokerDiscardIndication() || d.HasInternalDiscardIndication(),
	}
	r.Sent = r.received
	if t, ok := m.GetSenderTimestamp(); ok {
		r.Sent = t
	}
	if s, ok := m.GetPayloadAsString(); ok {
		r.Payload = s
	} else {
		b, _ := m.GetPayloadAsBytes()
		r.Payload = string(b)
	}
	return r
}
