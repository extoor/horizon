# Changelog

## 0.5.1 (2026-12-29)

- `lang: ru` knows `KubeAPIWritesSlow` and `KubeDatastorePacketLoss`.

## 0.5.0 (2026-12-28)

- Alerts with `severity: info` get a blue card that lists all of them (up to 30), not the first 8.
- Reports: an info alert with the annotation `report` is a card with that headline and the summary of every alert as a line, without
  buttons and without an end.
- The list of a card is cut to the space Discord leaves: a card with many special characters could be too long and was refused.

## 0.4.3 (2026-12-28)

- An alert with the label `certificate` is named by its certificate.
- `lang: ru` knows alerts on cert-manager certificates, TLS checks, blackbox-exporter and Traefik.
- The short messages "over" and "new in this outage" are cards too, in green and red.

## 0.4.2 (2026-12-28)

- A loud card no longer says its name twice: the line above the card is gone, the mention is in the small print.
- `lang: ru` knows `KubeAPIWritesFailing` and `KubeAPIServerSilent`.

## 0.4.1 (2026-12-28)

- `lang: ru` knows `VolumeMedicNodeClosed`.

## 0.4.0 (2026-12-27)

- Runs without Kubernetes: `--state-file` keeps the open cards in a file, `--healthcheck` is the health check of the container;
  an example for docker compose in `deploy/compose/`.
- `lang: ru` knows the usual rules for hosts, blackbox-exporter and Prometheus itself (awesome-prometheus-alerts).
- A probe of blackbox-exporter is named by its whole address (it was cut to "https").

## 0.3.0 (2026-12-27)

- Lighter cards: what is wrong and a hint on top, below it the broken things in a list ("now" and "over"), the numbers of the
  rule in small print; shorter buttons.
- An alert about a host names the host, not the pod of node-exporter; the same thing reported twice is one line.
- Times of outages longer than a day have their date.
- Open cards are drawn again at the start, so that a new version shows them its way.

## 0.2.0 (2026-12-27)

- `lang: ru` names the alerts of kube-prometheus-stack, CloudNativePG and volume-medic in Russian and says what they mean;
  the original text stays below in small print.

## 0.1.2 (2026-12-27)

- The rules that send alerts past horizon stop as soon as it delivers again.
- The title names the service of an alert without a pod, node or volume.

## 0.1.1 (2026-12-27)

- The title names the job, volume, workload, pod or node an alert is about when its summary does not.

## 0.1.0 (2026-12-27)

- First version: one Discord card per outage, edited until it is over; critical alerts call the owner, the rest is silent.
- Buttons that mute the group for 1 or 8 hours and unmute it, only for listed users.
- State in a ConfigMap, texts in English and Russian, metrics.
- Helm chart, with rules that send critical alerts past horizon while it is down.
- Scripts that store the Discord secrets.
