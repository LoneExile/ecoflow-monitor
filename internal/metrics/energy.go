package metrics

import (
	"sync"
	"time"

	"github.com/LoneExile/ecoflow-monitor/internal/state"
	"github.com/prometheus/client_golang/prometheus"
)

// maxSampleGap caps the interval attributed to a single power sample. Telemetry
// normally arrives every few seconds over MQTT; a larger gap means samples were
// lost (device offline, app restart, reconnect). Integrating a stale power
// reading across such a gap would inflate the total, so the interval is clamped.
// The bound trades a small undercount during long stalls for never overstating
// energy on reconnect.
const maxSampleGap = 5 * time.Minute

// EnergyAccumulator integrates instantaneous power samples into cumulative
// watt-hours per device and exposes them as Prometheus counters. It is both a
// state.Store listener (OnSample, called on every telemetry update) and a
// prometheus.Collector (Collect, called at scrape time).
//
// Integration is sample-and-hold (left rectangle): the power observed at one
// update is treated as constant until the next update, so energy += power * dt.
// Because the counters accumulate on the update path — not at scrape time — the
// total is independent of Prometheus scrape timing.
type EnergyAccumulator struct {
	mu      sync.Mutex
	devices map[string]*deviceEnergy

	maxGap  time.Duration
	outDesc *prometheus.Desc
	inDesc  *prometheus.Desc
}

type deviceEnergy struct {
	name     string
	haveLast bool
	lastAt   time.Time
	lastOutW float64
	lastInW  float64
	outWh    float64
	inWh     float64
}

// NewEnergyAccumulator returns an accumulator ready to Subscribe to a store and
// register with a Prometheus registry.
func NewEnergyAccumulator() *EnergyAccumulator {
	return &EnergyAccumulator{
		devices: make(map[string]*deviceEnergy),
		maxGap:  maxSampleGap,
		outDesc: prometheus.NewDesc(
			"ecoflow_energy_output_watthours_total",
			"Cumulative energy drawn from the device output, integrated from pow_out_sum_w.",
			[]string{"sn", "name"}, nil,
		),
		inDesc: prometheus.NewDesc(
			"ecoflow_energy_input_watthours_total",
			"Cumulative energy received at the device input, integrated from pow_in_sum_w.",
			[]string{"sn", "name"}, nil,
		),
	}
}

// OnSample integrates the elapsed interval since the previous update at the
// last-held power, then records the new power. Safe to register via
// state.Store.Subscribe.
func (e *EnergyAccumulator) OnSample(s state.Sample) {
	outW, hasOut := s.Fields["pow_out_sum_w"]
	inW, hasIn := s.Fields["pow_in_sum_w"]
	// Nothing to integrate until at least one power field has ever been seen.
	if !hasOut && !hasIn {
		return
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	d := e.devices[s.SN]
	if d == nil {
		d = &deviceEnergy{}
		e.devices[s.SN] = d
	}
	if s.Name != "" {
		d.name = s.Name
	}

	// Only advance on strictly forward-moving timestamps; ignore duplicate or
	// out-of-order samples so lastAt never moves backward.
	if d.haveLast && s.UpdatedAt.After(d.lastAt) {
		dt := s.UpdatedAt.Sub(d.lastAt)
		if dt > e.maxGap {
			dt = e.maxGap
		}
		h := dt.Hours()
		d.outWh += d.lastOutW * h
		d.inWh += d.lastInW * h
	} else if d.haveLast {
		// Same or earlier timestamp: refresh held power but do not integrate.
		if hasOut {
			d.lastOutW = outW
		}
		if hasIn {
			d.lastInW = inW
		}
		return
	}

	if hasOut {
		d.lastOutW = outW
	}
	if hasIn {
		d.lastInW = inW
	}
	d.lastAt = s.UpdatedAt
	d.haveLast = true
}

// Describe is a no-op (unchecked collector); label sets are data-driven.
func (e *EnergyAccumulator) Describe(chan<- *prometheus.Desc) {}

// Collect emits the cumulative energy counters for every known device.
func (e *EnergyAccumulator) Collect(ch chan<- prometheus.Metric) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for sn, d := range e.devices {
		ch <- prometheus.MustNewConstMetric(e.outDesc, prometheus.CounterValue, d.outWh, sn, d.name)
		ch <- prometheus.MustNewConstMetric(e.inDesc, prometheus.CounterValue, d.inWh, sn, d.name)
	}
}
