**English** | [Українська](README.uk.md) | [Русский](README.ru.md)

# horizon

[![CI](https://github.com/extoor/horizon/actions/workflows/ci.yml/badge.svg)](https://github.com/extoor/horizon/actions/workflows/ci.yml)
[![Images](https://github.com/extoor/horizon/actions/workflows/images.yml/badge.svg)](https://github.com/extoor/horizon/actions/workflows/images.yml)
[![Scan](https://github.com/extoor/horizon/actions/workflows/scan.yml/badge.svg)](https://github.com/extoor/horizon/actions/workflows/scan.yml)
[![License](https://img.shields.io/github/license/extoor/horizon)](LICENSE)
![Go](https://img.shields.io/github/go-mod/go-version/extoor/horizon)

Shows the alerts of [Alertmanager](https://prometheus.io/docs/alerting/latest/alertmanager/) as cards in Discord: one message
per outage, with buttons that mute it.

<img src="docs/img/cards-en.png" width="560" alt="Cards in Discord: an outage, its end, a muted warning">

## What it does

| Event | In Discord |
|---|---|
| Critical alert | red card, calls the owner |
| Other alert | yellow card in its own channel, without sound |
| Alert with `severity: info` | blue card in the same channel as the warnings; it lists all its alerts (up to 30), other cards the first 8 |
| The group changes | the same card is edited; a new critical alert also calls |
| A warning group turns critical | the yellow card is replaced by a red one |
| Everything is over | the card turns green and shows how long it took; after a critical outage a short note |
| Button 🔕 | a silence in Alertmanager for 1 or 8 hours, on the labels of the group; 🔔 lifts it |

The buttons work for the owner of the server, or for the users in `discord.owners`. They come over an outgoing connection: nothing
has to be reachable from the internet. If Discord does not take a message, Alertmanager sends it again.

With `lang: ru` the usual alerts of kube-prometheus-stack and awesome-prometheus-alerts get a Russian name and a hint ([texts/ru.txt](texts/ru.txt)); alerts
it does not know keep their own text.

### Reports

An alert with `severity: info` and the annotation `report` is a report, for example on the backups of the day: `report` is the headline
of the card, the `summary` of every alert one line, sorted. A report has no buttons and does not change when its alerts are over.

```yaml
- alert: BackupReport
  expr: backup_age_seconds and on () (time() - backup_run_timestamp_seconds < 3600)
  labels: {severity: info}
  annotations:
    report: Daily backups
    summary: "{{ $labels.target }}: newest copy {{ $value | humanizeDuration }} old"
```

Give it a route with `group_by: [alertname]`, so that it is one card.

## Install

1. [Create an application](https://discord.com/developers/applications) with a bot, copy its token, invite it with the scope `bot`
   and the permissions *View Channels* and *Send Messages*.
2. Create the token that Alertmanager will send: `(umask 077; openssl rand -hex 32 > <file>)`
3. Install the chart:

```sh
kubectl create secret generic horizon -n monitoring \
  --from-file=bot-token=<file> --from-file=webhook-token=<file>
helm upgrade --install horizon deploy/helm/horizon -n monitoring \
  --set-string discord.critical=<channel ID>,discord.warning=<channel ID>
```

4. Point Alertmanager to it:

```yaml
route:
  receiver: horizon
  group_by: [alertname, namespace]
  routes:
    - {matchers: ['alertname=~"Watchdog|InfoInhibitor"'], receiver: none}
    - {matchers: ['route="direct"'], receiver: direct}
receivers:
  - name: none
  - name: horizon
    webhook_configs:
      - url: http://horizon.monitoring.svc:8080/alerts
        send_resolved: true
        http_config: {authorization: {credentials_file: /etc/alertmanager/secrets/horizon/webhook-token}}
  - name: direct
    discord_configs:
      - webhook_url_file: /etc/alertmanager/secrets/horizon-direct/url
```

## Without Kubernetes

[deploy/compose/compose.yml](deploy/compose/compose.yml) runs it with docker compose, the open cards are kept in a file. Steps 1, 2
and 4 are the same, with `http://horizon:8080/alerts` as the address. Alertmanager needs to read a copy of `webhook-token`.
Every Alertmanager needs its own horizon with its own bot: Discord sends the clicks on buttons to all connections of a bot.
The rules for a horizon that is down come with the chart; here keep a second receiver for critical alerts.

## When horizon itself is down

It runs as one copy and moves to another node 30 seconds after its node is marked dead. `rules.enabled=true` adds
Prometheus rules that repeat critical alerts with the label `route="direct"` while it does not deliver; the receiver `direct` above
sends them through a plain Discord webhook. The rules take horizon to be the only webhook receiver of Alertmanager.

Metrics on `:8080/metrics`: `horizon_open_cards`, `horizon_gateway_connected`, `horizon_notifications_total`,
`horizon_notification_errors_total`, `horizon_last_delivery_timestamp_seconds`. Settings:
[values.yaml](deploy/helm/horizon/values.yaml), `horizon --help`.
