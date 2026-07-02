package ecoflow

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"math/rand"
	"strings"
	"time"

	"github.com/LoneExile/ecoflow-monitor/internal/ecoflow/pb"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	"google.golang.org/protobuf/proto"
)

// Device identifies a bound EcoFlow unit to monitor.
type Device struct {
	SN   string
	Name string
}

// SampleFunc receives decoded telemetry for a device.
type SampleFunc func(sn, name string, fields map[string]float64, at time.Time)

// Runner maintains the authenticated MQTT session and streams telemetry.
type Runner struct {
	API             *APIClient
	Devices         []Device
	RefreshInterval time.Duration
	OnSample        SampleFunc
	Logger          *slog.Logger
}

// Run blocks until ctx is cancelled, keeping an authenticated MQTT session alive
// and periodically re-authenticating to rotate the session certificate.
func (r *Runner) Run(ctx context.Context) error {
	backoff := time.Second
	for {
		if err := r.session(ctx); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			r.Logger.Error("mqtt session ended, retrying", "err", err, "backoff", backoff)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoff):
			}
			if backoff < 60*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = time.Second
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

// session authenticates, connects, and stays connected until the refresh timer
// fires or the context is cancelled. Returning nil means "refresh"; an error
// means the caller should back off and retry.
func (r *Runner) session(ctx context.Context) error {
	authCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	creds, err := r.API.Authenticate(authCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("authenticate: %w", err)
	}
	r.Logger.Info("authenticated", "userId", creds.UserID, "broker", fmt.Sprintf("%s:%d", creds.Host, creds.Port))

	opts := mqtt.NewClientOptions()
	opts.AddBroker(fmt.Sprintf("ssl://%s:%d", creds.Host, creds.Port))
	opts.SetClientID(fmt.Sprintf("ANDROID_%016X_%s", rand.Uint64(), creds.UserID))
	opts.SetUsername(creds.Account)
	opts.SetPassword(creds.Password)
	opts.SetTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12})
	opts.SetAutoReconnect(true)
	opts.SetConnectRetry(true)
	opts.SetKeepAlive(30 * time.Second)
	opts.SetOrderMatters(false)
	opts.SetDefaultPublishHandler(func(_ mqtt.Client, m mqtt.Message) {
		r.handleMessage(m.Topic(), m.Payload())
	})
	opts.SetOnConnectHandler(func(c mqtt.Client) {
		r.onConnect(c, creds.UserID)
	})
	opts.SetConnectionLostHandler(func(_ mqtt.Client, err error) {
		r.Logger.Warn("mqtt connection lost", "err", err)
	})

	client := mqtt.NewClient(opts)
	if tok := client.Connect(); tok.WaitTimeout(30*time.Second) && tok.Error() != nil {
		return fmt.Errorf("mqtt connect: %w", tok.Error())
	}
	defer client.Disconnect(500)

	timer := time.NewTimer(r.RefreshInterval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		r.Logger.Info("refreshing session certificate")
		return nil
	}
}

func (r *Runner) onConnect(c mqtt.Client, userID string) {
	for _, d := range r.Devices {
		dataTopic := fmt.Sprintf("/app/device/property/%s", d.SN)
		getReply := fmt.Sprintf("/app/%s/%s/thing/property/get_reply", userID, d.SN)
		for _, t := range []string{dataTopic, getReply} {
			if tok := c.Subscribe(t, 1, nil); tok.Wait() && tok.Error() != nil {
				r.Logger.Error("subscribe failed", "topic", t, "err", tok.Error())
			}
		}
		// Trigger a full snapshot so we don't wait for the next spontaneous push.
		if payload, err := buildGetQuota(); err == nil {
			getTopic := fmt.Sprintf("/app/%s/%s/thing/property/get", userID, d.SN)
			c.Publish(getTopic, 1, false, payload)
		}
		r.Logger.Info("subscribed", "sn", d.SN, "name", d.Name)
	}
}

func (r *Runner) handleMessage(topic string, payload []byte) {
	sn := r.snFromTopic(topic)
	if sn == "" {
		return
	}
	fields := Decode(payload)
	if len(fields) == 0 {
		return
	}
	r.OnSample(sn, r.nameFor(sn), fields, time.Now())
}

func (r *Runner) snFromTopic(topic string) string {
	for _, d := range r.Devices {
		if strings.Contains(topic, d.SN) {
			return d.SN
		}
	}
	return ""
}

func (r *Runner) nameFor(sn string) string {
	for _, d := range r.Devices {
		if d.SN == sn {
			return d.Name
		}
	}
	return ""
}

// buildGetQuota builds the "send everything" request: a Delta3SendHeaderMsg with
// a single header carrying only src/dest/seq/from (no pdata), which the firmware
// answers with a full multi-header snapshot on the get_reply topic.
func buildGetQuota() ([]byte, error) {
	h := &pb.Delta3Header{
		Src:  proto.Int32(32),
		Dest: proto.Int32(32),
		Seq:  proto.Int32(int32(rand.Int31())),
		From: proto.String("ecoflow-monitor"),
	}
	pkt := &pb.Delta3SendHeaderMsg{Msg: []*pb.Delta3Header{h}}
	return proto.Marshal(pkt)
}
