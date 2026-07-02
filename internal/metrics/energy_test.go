package metrics

import (
	"math"
	"testing"
	"time"

	"github.com/LoneExile/ecoflow-monitor/internal/state"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

// gatherWh registers acc in a fresh registry, gathers, and returns the counter
// value for the given metric name and device serial.
func gatherWh(t *testing.T, acc *EnergyAccumulator, metric, sn string) float64 {
	t.Helper()
	reg := prometheus.NewPedanticRegistry()
	if err := reg.Register(acc); err != nil {
		t.Fatalf("register: %v", err)
	}
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	for _, mf := range mfs {
		if mf.GetName() != metric {
			continue
		}
		for _, m := range mf.Metric {
			if labelValue(m, "sn") == sn {
				return m.GetCounter().GetValue()
			}
		}
	}
	t.Fatalf("metric %s{sn=%q} not found", metric, sn)
	return 0
}

func labelValue(m *dto.Metric, name string) string {
	for _, l := range m.Label {
		if l.GetName() == name {
			return l.GetValue()
		}
	}
	return ""
}

func sample(sn, name string, out, in float64, at time.Time) state.Sample {
	return state.Sample{
		SN:        sn,
		Name:      name,
		Fields:    map[string]float64{"pow_out_sum_w": out, "pow_in_sum_w": in},
		UpdatedAt: at,
	}
}

func approx(got, want float64) bool { return math.Abs(got-want) < 1e-6 }

// Sample-and-hold: each reading's power is integrated over the interval until
// the next reading.
func TestEnergyAccumulatorSampleAndHold(t *testing.T) {
	acc := NewEnergyAccumulator()
	acc.maxGap = 24 * time.Hour // exercise pure integration, not the reconnect clamp
	base := time.Unix(1_700_000_000, 0)

	acc.OnSample(sample("SN1", "dev", 100, 30, base))               // seed, no integration
	acc.OnSample(sample("SN1", "dev", 100, 30, base.Add(time.Hour))) // hold 100W/30W for 1h
	acc.OnSample(sample("SN1", "dev", 200, 0, base.Add(2*time.Hour))) // hold 100W/30W for 1h more

	if got := gatherWh(t, acc, "ecoflow_energy_output_watthours_total", "SN1"); !approx(got, 200) {
		t.Errorf("output Wh = %v, want 200", got)
	}
	if got := gatherWh(t, acc, "ecoflow_energy_input_watthours_total", "SN1"); !approx(got, 60) {
		t.Errorf("input Wh = %v, want 60", got)
	}
}

// A gap larger than maxSampleGap is clamped so a stale reading cannot inflate
// the total on reconnect.
func TestEnergyAccumulatorGapClamp(t *testing.T) {
	acc := NewEnergyAccumulator()
	base := time.Unix(1_700_000_000, 0)

	acc.OnSample(sample("SN1", "dev", 120, 0, base))
	acc.OnSample(sample("SN1", "dev", 120, 0, base.Add(time.Hour))) // 1h gap -> clamped to 5m

	want := 120.0 * (maxSampleGap.Hours()) // 120W held for 5 minutes
	if got := gatherWh(t, acc, "ecoflow_energy_output_watthours_total", "SN1"); !approx(got, want) {
		t.Errorf("output Wh = %v, want %v", got, want)
	}
}

// Duplicate or out-of-order timestamps must not integrate or move time backward.
func TestEnergyAccumulatorOutOfOrder(t *testing.T) {
	acc := NewEnergyAccumulator()
	acc.maxGap = 24 * time.Hour
	base := time.Unix(1_700_000_000, 0)

	acc.OnSample(sample("SN1", "dev", 100, 0, base.Add(time.Hour)))
	acc.OnSample(sample("SN1", "dev", 100, 0, base))                 // earlier: ignored
	acc.OnSample(sample("SN1", "dev", 100, 0, base.Add(time.Hour)))  // duplicate ts: ignored
	acc.OnSample(sample("SN1", "dev", 100, 0, base.Add(90*time.Minute))) // +30m forward

	want := 100.0 * 0.5 // 100W for 30 minutes
	if got := gatherWh(t, acc, "ecoflow_energy_output_watthours_total", "SN1"); !approx(got, want) {
		t.Errorf("output Wh = %v, want %v", got, want)
	}
}
