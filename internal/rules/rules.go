// Package rules evaluates threshold rules against incoming telemetry and fires
// webhook actions (e.g. shut down a Proxmox node or reboot a router) when a
// condition holds for a configured duration. Actions are edge-triggered and
// rate-limited by a per-rule cooldown.
package rules

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"text/template"
	"time"

	"github.com/LoneExile/ecoflow-monitor/internal/config"
	"github.com/LoneExile/ecoflow-monitor/internal/state"
)

type ruleState struct {
	firstTrue time.Time
	lastFired time.Time
}

// Engine holds compiled rules and their runtime firing state.
type Engine struct {
	rules  []config.Rule
	logger *slog.Logger

	mu    sync.Mutex
	state map[string]*ruleState
	now   func() time.Time // injectable for tests
}

// New builds a rules engine.
func New(rules []config.Rule, logger *slog.Logger) *Engine {
	return &Engine{
		rules:  rules,
		logger: logger,
		state:  make(map[string]*ruleState),
		now:    time.Now,
	}
}

// OnSample is a state.Listener: evaluate every rule against the sample.
func (e *Engine) OnSample(s state.Sample) {
	now := e.now()
	for i := range e.rules {
		r := e.rules[i]
		if r.SN != "" && r.SN != s.SN {
			continue
		}
		val, ok := s.Fields[r.Field]
		if !ok {
			continue
		}
		key := r.Name + "|" + s.SN
		if e.shouldFire(key, r, val, now) {
			go e.fire(r, s, val)
		}
	}
}

func (e *Engine) shouldFire(key string, r config.Rule, val float64, now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	rs := e.state[key]
	if rs == nil {
		rs = &ruleState{}
		e.state[key] = rs
	}
	if !compare(val, r.Op, r.Value) {
		rs.firstTrue = time.Time{} // condition cleared; reset dwell timer
		return false
	}
	if rs.firstTrue.IsZero() {
		rs.firstTrue = now
	}
	if now.Sub(rs.firstTrue) < r.For.D() {
		return false
	}
	if !rs.lastFired.IsZero() && now.Sub(rs.lastFired) < r.Cooldown.D() {
		return false
	}
	rs.lastFired = now
	return true
}

func compare(a float64, op string, b float64) bool {
	switch op {
	case "<":
		return a < b
	case "<=":
		return a <= b
	case ">":
		return a > b
	case ">=":
		return a >= b
	case "==":
		return a == b
	case "!=":
		return a != b
	default:
		return false
	}
}

type templateData struct {
	Rule      string
	SN        string
	Name      string
	Field     string
	Value     float64
	Threshold float64
}

func (e *Engine) fire(r config.Rule, s state.Sample, val float64) {
	w := r.Webhook
	data := templateData{
		Rule: r.Name, SN: s.SN, Name: s.Name, Field: r.Field, Value: val, Threshold: r.Value,
	}
	urlStr, err := render(w.URL, data)
	if err != nil {
		e.logger.Error("rule url template", "rule", r.Name, "err", err)
		return
	}
	bodyStr, err := render(w.Body, data)
	if err != nil {
		e.logger.Error("rule body template", "rule", r.Name, "err", err)
		return
	}

	timeout := 10 * time.Second
	if w.TimeoutSeconds > 0 {
		timeout = time.Duration(w.TimeoutSeconds) * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, w.Method, urlStr, bytes.NewBufferString(bodyStr))
	if err != nil {
		e.logger.Error("rule request build", "rule", r.Name, "err", err)
		return
	}
	for k, v := range w.Headers {
		hv, err := render(v, data)
		if err != nil {
			e.logger.Error("rule header template", "rule", r.Name, "header", k, "err", err)
			return
		}
		req.Header.Set(k, hv)
	}

	client := &http.Client{Timeout: timeout}
	if w.InsecureSkipTLS {
		client.Transport = &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	}

	e.logger.Warn("rule firing", "rule", r.Name, "sn", s.SN, "field", r.Field, "value", val, "op", r.Op, "threshold", r.Value, "url", urlStr)
	resp, err := client.Do(req)
	if err != nil {
		e.logger.Error("rule webhook failed", "rule", r.Name, "err", err)
		return
	}
	defer resp.Body.Close()
	e.logger.Info("rule webhook done", "rule", r.Name, "status", resp.StatusCode)
}

func render(tmpl string, data templateData) (string, error) {
	if tmpl == "" {
		return "", nil
	}
	t, err := template.New("t").Parse(tmpl)
	if err != nil {
		return "", fmt.Errorf("parse: %w", err)
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("execute: %w", err)
	}
	return buf.String(), nil
}
