# ecoflow-monitor

A small Go backend service that streams **live EcoFlow DELTA 3 telemetry** (battery %, input/output watts, remaining time) and exposes it for other systems to consume:

- **REST JSON API** — `GET /state`, `GET /state/{sn}`
- **Prometheus metrics** — `GET /metrics` (scrape into Grafana)
- **Rules engine** — threshold conditions fire webhooks (e.g. shut down a Proxmox node or reboot a router when the battery gets low)
- **MQTT re-publish** — forward decoded values to your own broker (Home Assistant, Node-RED)

It uses EcoFlow's **private app API** (the same one the mobile app uses), authenticated with your account email + password. This is deliberate: the public *IoT Open Platform / Developer* API refuses telemetry for the DELTA 3 (`code 1006 "current device is not allowed to get device info"`) and its cloud MQTT stays silent for the model, so the developer keys are a dead end here. The private path has no such model gate.

> ⚠️ **Unofficial.** This talks to undocumented EcoFlow endpoints and decodes a reverse-engineered protobuf schema. It can break when EcoFlow changes their app protocol. Protocol/field mapping credit: [tolwi/hassio-ecoflow-cloud](https://github.com/tolwi/hassio-ecoflow-cloud) and [foxthefox/ioBroker.ecoflow-mqtt](https://github.com/foxthefox/ioBroker.ecoflow-mqtt).

## How it works

```
/auth/login (email + base64 password)  ->  token, userId
/iot-auth/app/certification (Bearer)   ->  MQTT account/password @ mqtt-e.ecoflow.com:8883
MQTT/TLS subscribe /app/device/property/<sn>            (continuous telemetry)
          subscribe /app/<userId>/<sn>/thing/property/get_reply (snapshot)
          publish   /app/<userId>/<sn>/thing/property/get       (trigger snapshot)
payload = protobuf (Delta3HeaderMessage) -> per-header XOR decode -> flatten numeric fields
```

The battery percentage the app shows is `cms_batt_soc`. Other key fields: `bms_batt_soc`, `pow_in_sum_w`, `pow_out_sum_w`, `cms_chg_rem_time`, `bms_dsg_rem_time`. Every decoded numeric field is exposed as `ecoflow_field{field="..."}`; the common ones also get friendly metric names (see below).

## Configuration

Copy `config.example.yaml` to `config.yaml` and edit. **Secrets never live in the file** — they come from environment variables, and `${VAR}` placeholders in the file are expanded from the environment.

| Env var | Purpose |
|---|---|
| `EF_EMAIL` | EcoFlow app account email (or set `ecoflow.email`) |
| `EF_PASSWORD` | EcoFlow app account password (**required**) |
| `EF_API_HOST` | override API host (America: `api-a.ecoflow.com`) |
| `REPUBLISH_PASS` | local MQTT broker password (if republish enabled) |
| `CONFIG_PATH` | config file path (default `config.yaml`) |

> The account must not have 2FA blocking password login. Your credentials are your own EcoFlow account.

## Run

```bash
go build ./cmd/ecoflow-monitor
EF_EMAIL='you@example.com' EF_PASSWORD='...' ./ecoflow-monitor --config config.yaml
```

Check it:

```bash
curl localhost:8080/state
curl localhost:8080/metrics | grep ecoflow_
```

## Prometheus metrics

| Metric | Meaning |
|---|---|
| `ecoflow_battery_soc_percent{sn,name}` | battery % (app value, `cms_batt_soc`) |
| `ecoflow_bms_soc_percent{sn,name}` | raw BMS pack % |
| `ecoflow_input_power_watts{sn,name}` | total input W |
| `ecoflow_output_power_watts{sn,name}` | total output W |
| `ecoflow_charge_remaining_minutes{sn,name}` | est. charge time |
| `ecoflow_discharge_remaining_minutes{sn,name}` | est. discharge time |
| `ecoflow_energy_output_watthours_total{sn,name}` | cumulative Wh out (counter) |
| `ecoflow_energy_input_watthours_total{sn,name}` | cumulative Wh in (counter) |
| `ecoflow_field{sn,name,field}` | every decoded field, raw |
| `ecoflow_last_update_timestamp_seconds{sn,name}` | last telemetry time |
| `ecoflow_up{sn,name}` | 1 once telemetry seen |

## Rules → webhooks

Edge-triggered threshold rules. A rule fires once when its condition has held for `for`, then waits `cooldown` before firing again. Webhook `url`, `body`, and header values are Go templates with `{{.SN}} {{.Name}} {{.Field}} {{.Value}} {{.Threshold}} {{.Rule}}`. See `config.example.yaml` for a Proxmox-shutdown and router-reboot example.

## Docker

```bash
docker build -t ecoflow-monitor .
docker run --rm -p 8080:8080 \
  -e EF_EMAIL='you@example.com' -e EF_PASSWORD='...' \
  -v "$PWD/config.yaml:/app/config.yaml:ro" \
  ecoflow-monitor
```

## Publishing the image

CI (`.github/workflows/ci.yml`) vets, tests, and builds the image on every push — **it does not push**. `.github/workflows/release.yml` builds and pushes on a version tag (`git tag v0.1.0 && git push --tags`), defaulting to GHCR. To target your own registry, set `REGISTRY`/`IMAGE` in that workflow and add `REGISTRY_USERNAME` / `REGISTRY_PASSWORD` secrets. Nothing deploys until you push a tag.

## Regenerating the protobuf bindings

```bash
protoc --proto_path=internal/ecoflow/pb \
  --go_out=. --go_opt=module=github.com/LoneExile/ecoflow-monitor \
  --go_opt=Mef_delta3.proto=github.com/LoneExile/ecoflow-monitor/internal/ecoflow/pb \
  ef_delta3.proto
```

## License

MIT — see [LICENSE](LICENSE).
