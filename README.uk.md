[English](README.md) | **Українська** | [Русский](README.ru.md)

# horizon

[![CI](https://github.com/extoor/horizon/actions/workflows/ci.yml/badge.svg)](https://github.com/extoor/horizon/actions/workflows/ci.yml)
[![Images](https://github.com/extoor/horizon/actions/workflows/images.yml/badge.svg)](https://github.com/extoor/horizon/actions/workflows/images.yml)
[![Scan](https://github.com/extoor/horizon/actions/workflows/scan.yml/badge.svg)](https://github.com/extoor/horizon/actions/workflows/scan.yml)
[![License](https://img.shields.io/github/license/extoor/horizon)](LICENSE)
![Go](https://img.shields.io/github/go-mod/go-version/extoor/horizon)

Показує алерти [Alertmanager](https://prometheus.io/docs/alerting/latest/alertmanager/) картками в Discord: одне повідомлення на
аварію, з кнопками, які її заглушують.

<img src="docs/img/cards-en.png" width="560" alt="Картки в Discord: аварія, її кінець, заглушене попередження">

## Що він робить

| Подія | У Discord |
|---|---|
| Критичний алерт | червона картка, кличе власника |
| Інший алерт | жовта картка у своєму каналі, без звуку |
| Алерт із `severity: info` | синя картка в тому ж каналі, що й попередження; показує всі свої алерти (до 30), інші картки — перші 8 |
| Група змінилася | редагується та сама картка; новий критичний алерт ще й кличе |
| Група попереджень стала критичною | жовта картка замінюється червоною |
| Усе скінчилося | картка зеленіє й показує, скільки тривала аварія; після критичної ще коротка нотатка |
| Кнопка 🔕 | тиша в Alertmanager на 1 або 8 годин за мітками групи; 🔔 її знімає |

Кнопки працюють для власника сервера або для користувачів з `discord.owners`. Вони приходять вихідним з'єднанням: нічого не треба
відкривати в інтернет. Якщо Discord не прийняв повідомлення, Alertmanager надішле його ще раз.

З `lang: ru` звичайні алерти kube-prometheus-stack і awesome-prometheus-alerts отримують російську назву й підказку ([texts/ru.txt](texts/ru.txt)); невідомі
йому алерти зберігають свій текст.

### Звіти

Алерт із `severity: info` та анотацією `report` — це звіт, наприклад про бекапи за день: `report` стає заголовком картки, а `summary`
кожного алерту — одним рядком, за абеткою. У звіту немає кнопок, і він не змінюється, коли його алерти закінчуються.

```yaml
- alert: BackupReport
  expr: backup_age_seconds and on () (time() - backup_run_timestamp_seconds < 3600)
  labels: {severity: info}
  annotations:
    report: Щоденні бекапи
    summary: "{{ $labels.target }}: найновішій копії {{ $value | humanizeDuration }}"
```

Додайте для нього маршрут із `group_by: [alertname]`, щоб це була одна картка.

## Встановлення

1. [Створіть застосунок](https://discord.com/developers/applications) з ботом, скопіюйте його токен, запросіть його зі scope `bot`
   і правами *View Channels* та *Send Messages*.
2. Створіть токен, який надсилатиме Alertmanager: `(umask 077; openssl rand -hex 32 > <file>)`
3. Встановіть чарт:

```sh
kubectl create secret generic horizon -n monitoring \
  --from-file=bot-token=<file> --from-file=webhook-token=<file>
helm upgrade --install horizon deploy/helm/horizon -n monitoring \
  --set-string discord.critical=<channel ID>,discord.warning=<channel ID>
```

4. Направте на нього Alertmanager:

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

[deploy/compose/compose.yml](deploy/compose/compose.yml) запускає його через docker compose, відкриті картки зберігаються у файлі.
Кроки 1, 2 і 4 ті самі, адреса `http://horizon:8080/alerts`. Alertmanager має читати копію `webhook-token`.
Кожному Alertmanager потрібен свій horizon зі своїм ботом: Discord надсилає натискання кнопок усім з'єднанням бота.
Правила на випадок, коли horizon не працює, є лише в чарті; тут залиште для критичних алертів другого отримувача.

## Коли не працює сам horizon

Він працює в одній копії і переходить на іншу ноду через 30 секунд після того, як його ноду позначено мертвою.
`rules.enabled=true` додає правила Prometheus, які повторюють критичні алерти з міткою `route="direct"`, поки він не доставляє;
отримувач `direct` вище надсилає їх звичайним вебхуком Discord. Правила вважають horizon єдиним webhook-отримувачем Alertmanager.

Метрики на `:8080/metrics`: `horizon_open_cards`, `horizon_gateway_connected`, `horizon_notifications_total`,
`horizon_notification_errors_total`, `horizon_last_delivery_timestamp_seconds`. Налаштування:
[values.yaml](deploy/helm/horizon/values.yaml), `horizon --help`.
