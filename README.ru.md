[English](README.md) | [Українська](README.uk.md) | **Русский**

# horizon

[![CI](https://github.com/extoor/horizon/actions/workflows/ci.yml/badge.svg)](https://github.com/extoor/horizon/actions/workflows/ci.yml)
[![Images](https://github.com/extoor/horizon/actions/workflows/images.yml/badge.svg)](https://github.com/extoor/horizon/actions/workflows/images.yml)
[![Scan](https://github.com/extoor/horizon/actions/workflows/scan.yml/badge.svg)](https://github.com/extoor/horizon/actions/workflows/scan.yml)
[![License](https://img.shields.io/github/license/extoor/horizon)](LICENSE)
![Go](https://img.shields.io/github/go-mod/go-version/extoor/horizon)

Показывает алерты [Alertmanager](https://prometheus.io/docs/alerting/latest/alertmanager/) карточками в Discord: одно сообщение на
аварию, с кнопками, которые её заглушают.

<img src="docs/img/cards-ru.png" width="560" alt="Карточки в Discord: авария, её конец, заглушённое предупреждение">

## Что он делает

| Событие | В Discord |
|---|---|
| Критический алерт | красная карточка, зовёт владельца |
| Другой алерт | жёлтая карточка в своём канале, без звука |
| Алерт с `severity: info` | синяя карточка в том же канале, что и предупреждения; показывает все свои алерты (до 30), другие карточки — первые 8 |
| Группа изменилась | правится та же карточка; новый критический алерт ещё и зовёт |
| Группа предупреждений стала критической | жёлтая карточка заменяется красной |
| Всё закончилось | карточка зеленеет и показывает, сколько длилась авария; после критической ещё короткая заметка |
| Кнопка 🔕 | тишина в Alertmanager на 1 или 8 часов по меткам группы; 🔔 её снимает |

Кнопки работают для владельца сервера или для пользователей из `discord.owners`. Они приходят по исходящему соединению: ничего не
нужно открывать в интернет. Если Discord не принял сообщение, Alertmanager отправит его ещё раз.

С `lang: ru` обычные алерты kube-prometheus-stack и awesome-prometheus-alerts получают русское название и подсказку ([texts/ru.txt](texts/ru.txt)); незнакомые
ему алерты сохраняют свой текст.

### Отчёты

Алерт с `severity: info` и аннотацией `report` — это отчёт, например о бэкапах за день: `report` становится заголовком карточки, а
`summary` каждого алерта — одной строкой, по алфавиту. У отчёта нет кнопок, и он не меняется, когда его алерты заканчиваются.

```yaml
- alert: BackupReport
  expr: backup_age_seconds and on () (time() - backup_run_timestamp_seconds < 3600)
  labels: {severity: info}
  annotations:
    report: Ежедневные бэкапы
    summary: "{{ $labels.target }}: новейшей копии {{ $value | humanizeDuration }}"
```

Добавьте для него маршрут с `group_by: [alertname]`, чтобы это была одна карточка.

## Установка

1. [Создайте приложение](https://discord.com/developers/applications) с ботом, скопируйте его токен, пригласите его со scope `bot`
   и правами *View Channels* и *Send Messages*.
2. Создайте токен, который будет слать Alertmanager: `(umask 077; openssl rand -hex 32 > <file>)`
3. Установите чарт:

```sh
kubectl create secret generic horizon -n monitoring \
  --from-file=bot-token=<file> --from-file=webhook-token=<file>
helm upgrade --install horizon deploy/helm/horizon -n monitoring \
  --set-string discord.critical=<channel ID>,discord.warning=<channel ID>
```

4. Направьте на него Alertmanager:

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

## Без Kubernetes

[deploy/compose/compose.yml](deploy/compose/compose.yml) запускает его через docker compose, открытые карточки хранятся в файле.
Шаги 1, 2 и 4 те же, адрес `http://horizon:8080/alerts`. Alertmanager должен читать копию `webhook-token`.
Каждому Alertmanager нужен свой horizon со своим ботом: Discord отправляет нажатия кнопок всем соединениям бота.
Правила на случай, когда horizon не работает, есть только в чарте; здесь оставьте для критических алертов второго получателя.

## Когда не работает сам horizon

Он работает в одной копии и переезжает на другую ноду через 30 секунд после того, как его нода помечена мёртвой.
`rules.enabled=true` добавляет правила Prometheus, которые повторяют критические алерты с меткой `route="direct"`, пока он не
доставляет; получатель `direct` выше шлёт их обычным вебхуком Discord. Правила считают horizon единственным webhook-получателем
Alertmanager.

Метрики на `:8080/metrics`: `horizon_open_cards`, `horizon_gateway_connected`, `horizon_notifications_total`,
`horizon_notification_errors_total`, `horizon_last_delivery_timestamp_seconds`. Настройки:
[values.yaml](deploy/helm/horizon/values.yaml), `horizon --help`.
