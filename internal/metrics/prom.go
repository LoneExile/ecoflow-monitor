// Package metrics exposes device telemetry as Prometheus metrics. The collector
// reads the current state at scrape time, so there is no separate metric-update
// path to keep in sync.
package metrics

import (
	"github.com/LoneExile/ecoflow-monitor/internal/state"
	"github.com/prometheus/client_golang/prometheus"
)

// friendlyNames maps raw EcoFlow field names to nice, unit-suffixed metric names.
var friendlyNames = map[string]string{
	"cms_batt_soc":     "ecoflow_battery_soc_percent",
	"bms_batt_soc":     "ecoflow_bms_soc_percent",
	"pow_in_sum_w":     "ecoflow_input_power_watts",
	"pow_out_sum_w":    "ecoflow_output_power_watts",
	"cms_chg_rem_time": "ecoflow_charge_remaining_minutes",
	"bms_chg_rem_time": "ecoflow_bms_charge_remaining_minutes",
	"bms_dsg_rem_time": "ecoflow_discharge_remaining_minutes",
}

// Collector implements prometheus.Collector over the state store.
type Collector struct {
	store *state.Store

	fieldDesc      *prometheus.Desc
	lastUpdateDesc *prometheus.Desc
	upDesc         *prometheus.Desc
	friendly       map[string]*prometheus.Desc
}

// NewCollector builds and returns a collector for the given store.
func NewCollector(store *state.Store) *Collector {
	c := &Collector{
		store: store,
		fieldDesc: prometheus.NewDesc(
			"ecoflow_field",
			"Raw EcoFlow telemetry field value.",
			[]string{"sn", "name", "field"}, nil,
		),
		lastUpdateDesc: prometheus.NewDesc(
			"ecoflow_last_update_timestamp_seconds",
			"Unix timestamp of the most recent telemetry for the device.",
			[]string{"sn", "name"}, nil,
		),
		upDesc: prometheus.NewDesc(
			"ecoflow_up",
			"1 if telemetry has been received for the device.",
			[]string{"sn", "name"}, nil,
		),
		friendly: make(map[string]*prometheus.Desc),
	}
	for raw, metric := range friendlyNames {
		c.friendly[raw] = prometheus.NewDesc(metric, "EcoFlow "+raw+".", []string{"sn", "name"}, nil)
	}
	return c
}

// Describe is intentionally a no-op (unchecked collector) because label sets are
// data-driven; this is permitted by the Prometheus client.
func (c *Collector) Describe(chan<- *prometheus.Desc) {}

// Collect emits current metrics for every known device.
func (c *Collector) Collect(ch chan<- prometheus.Metric) {
	for _, s := range c.store.All() {
		ch <- prometheus.MustNewConstMetric(c.upDesc, prometheus.GaugeValue, 1, s.SN, s.Name)
		ch <- prometheus.MustNewConstMetric(c.lastUpdateDesc, prometheus.GaugeValue,
			float64(s.UpdatedAt.Unix()), s.SN, s.Name)
		for field, val := range s.Fields {
			ch <- prometheus.MustNewConstMetric(c.fieldDesc, prometheus.GaugeValue, val, s.SN, s.Name, field)
			if d, ok := c.friendly[field]; ok {
				ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, val, s.SN, s.Name)
			}
		}
	}
}
