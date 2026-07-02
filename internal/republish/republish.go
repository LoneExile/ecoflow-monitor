// Package republish forwards decoded telemetry to a user-owned MQTT broker so
// local consumers (Home Assistant, Node-RED) can subscribe without touching the
// EcoFlow cloud.
package republish

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/LoneExile/ecoflow-monitor/internal/config"
	"github.com/LoneExile/ecoflow-monitor/internal/state"
	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// Publisher publishes samples to a local broker.
type Publisher struct {
	client   mqtt.Client
	prefix   string
	perField bool
	logger   *slog.Logger
}

// New connects to the configured broker and returns a Publisher.
func New(cfg config.Republish, password string, logger *slog.Logger) (*Publisher, error) {
	opts := mqtt.NewClientOptions()
	opts.AddBroker(cfg.Broker)
	clientID := cfg.ClientID
	if clientID == "" {
		clientID = "ecoflow-monitor"
	}
	opts.SetClientID(clientID)
	if cfg.Username != "" {
		opts.SetUsername(cfg.Username)
		opts.SetPassword(password)
	}
	opts.SetAutoReconnect(true)
	opts.SetConnectRetry(true)
	if cfg.InsecureSkipTLS {
		opts.SetTLSConfig(&tls.Config{InsecureSkipVerify: true})
	}

	client := mqtt.NewClient(opts)
	if tok := client.Connect(); tok.WaitTimeout(15*time.Second) && tok.Error() != nil {
		return nil, fmt.Errorf("republish connect %s: %w", cfg.Broker, tok.Error())
	}
	logger.Info("republish connected", "broker", cfg.Broker, "prefix", cfg.TopicPrefix)
	return &Publisher{client: client, prefix: cfg.TopicPrefix, perField: cfg.PerField, logger: logger}, nil
}

type payload struct {
	SN        string             `json:"sn"`
	Name      string             `json:"name"`
	Fields    map[string]float64 `json:"fields"`
	UpdatedAt string             `json:"updated_at"`
}

// OnSample is a state.Listener that publishes the merged snapshot.
func (p *Publisher) OnSample(s state.Sample) {
	buf, err := json.Marshal(payload{
		SN: s.SN, Name: s.Name, Fields: s.Fields, UpdatedAt: s.UpdatedAt.UTC().Format(time.RFC3339),
	})
	if err != nil {
		p.logger.Error("republish marshal", "err", err)
		return
	}
	p.client.Publish(fmt.Sprintf("%s/%s/state", p.prefix, s.SN), 0, true, buf)
	if p.perField {
		for field, val := range s.Fields {
			p.client.Publish(fmt.Sprintf("%s/%s/%s", p.prefix, s.SN, field), 0, true,
				strconv.FormatFloat(val, 'f', -1, 64))
		}
	}
}

// Close disconnects from the broker.
func (p *Publisher) Close() {
	if p.client != nil {
		p.client.Disconnect(500)
	}
}
