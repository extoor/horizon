package main

import (
	"cmp"
	"maps"
	"net"
	"slices"
	"strings"
	"time"
)

// notification is what Alertmanager posts to a webhook (version 4), only the fields used here.
type notification struct {
	GroupKey    string            `json:"groupKey"`
	Status      string            `json:"status"`
	GroupLabels map[string]string `json:"groupLabels"`
	Alerts      []alert           `json:"alerts"`
}

type alert struct {
	Status      string            `json:"status"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	Start       time.Time         `json:"startsAt"`
	End         time.Time         `json:"endsAt"`
	Source      string            `json:"generatorURL,omitempty"`
	Fingerprint string            `json:"fingerprint"`
	Object      string            `json:"object,omitempty"` // set by update from the labels
}

func (a alert) firing() bool   { return a.Status == "firing" }
func (a alert) critical() bool { return a.Labels["severity"] == "critical" }
func (a alert) info() bool     { return a.Labels["severity"] == "info" }

// name says what is wrong, title also with what: many rules have a summary like "Job failed to complete."
func (a alert) name(l *language) string {
	s := cmp.Or(l.texts[a.Labels["alertname"]].title, a.Annotations["summary"], a.Annotations["message"], a.Labels["alertname"], "alert")
	return strings.TrimSuffix(strings.TrimSpace(s), ".")
}

func (a alert) title(l *language) string {
	s := a.name(l)
	if a.Object == "" || strings.Contains(s, a.Object[strings.LastIndex(a.Object, "/")+1:]) {
		return s
	}
	return s + " · " + a.Object
}

// object finds the thing an alert is about, "" when no label names it.
func object(a alert) string {
	name, spaced := "", true
	pod := a.Labels["pod"]
	state, host := strings.Contains(pod, "kube-state-metrics"), strings.Contains(pod, "node-exporter")
	for _, l := range []string{"certificate", "job_name", "persistentvolumeclaim", "statefulset", "deployment", "daemonset", "horizontalpodautoscaler", "pod", "node", "instance", "service"} {
		v := a.Labels[l]
		// these only report: the pod of an exporter is not what is broken, for node-exporter it is its host
		if v == "" || l == "pod" && (state || host) || state && (l == "instance" || l == "service") {
			continue
		}
		name, spaced = v, l != "node" && l != "instance"
		break
	}
	if strings.Contains(name, "://") { // a probe of blackbox-exporter
		name = strings.TrimSuffix(name, "/")
	} else if host, _, err := net.SplitHostPort(name); err == nil {
		name = host
	}
	if ns := a.Labels["namespace"]; spaced && ns != "" && name != "" {
		name = ns + "/" + name
	}
	return cut(name, 150)
}

// order puts what matters first: firing before resolved, critical before the rest, then the oldest.
func order(alerts []alert) []alert {
	alerts = slices.Clone(alerts)
	rank := func(a alert) int {
		switch {
		case a.firing() && a.critical():
			return 0
		case a.firing():
			return 1
		}
		return 2
	}
	slices.SortStableFunc(alerts, func(a, b alert) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), a.Start.Compare(b.Start), cmp.Compare(a.Fingerprint, b.Fingerprint))
	})
	return alerts
}

// card is one message in Discord: one group of alerts from its first alert until all are over.
type card struct {
	ID       string            `json:"id"`
	Key      string            `json:"key"`
	Channel  string            `json:"channel"`
	Message  string            `json:"message"`
	Critical bool              `json:"critical"`
	Start    time.Time         `json:"start"`
	End      time.Time         `json:"end,omitzero"` // zero while it is open
	Labels   map[string]string `json:"labels"`       // of the group, the matchers of a silence
	Alerts   []alert           `json:"alerts"`
	Total    int               `json:"total"` // Alerts is cut to maxKept
	Known    []string          `json:"known"` // fingerprints of the critical alerts that were announced
	Silence  string            `json:"silence,omitempty"`
	Until    time.Time         `json:"until,omitzero"`
	missing  int               // rounds in a row in which Alertmanager did not know its alerts
}

const (
	maxKept   = 30             // alerts kept per card
	maxClosed = 50             // closed cards kept, so that a late repeat finds its card
	keepFor   = 24 * time.Hour // closed cards
)

func (c *card) open() bool { return c.End.IsZero() }

// info: nothing is wrong, all alerts of the card only tell something.
func (c *card) info() bool {
	return len(c.Alerts) > 0 && !slices.ContainsFunc(c.Alerts, func(a alert) bool { return !a.info() })
}

// report is the headline of a card that is a report: alerts with severity info and the annotation "report". "" for any other card.
func (c *card) report() string {
	if !c.info() {
		return ""
	}
	return c.Alerts[0].Annotations["report"]
}

func (c *card) update(n notification) {
	sorted := order(n.Alerts)
	c.Total = len(sorted)
	c.Alerts = sorted[:min(len(sorted), maxKept)]
	for i := range c.Alerts { // the state goes into a ConfigMap (1 MiB): keep what the card shows
		a := &c.Alerts[i]
		a.Object = object(*a)
		title := keep(a.Annotations, 200, "summary", "message")
		if i == 0 {
			maps.Copy(title, keep(a.Annotations, 700, "description", "runbook_url", "dashboard_url", "report"))
		}
		a.Annotations, a.Labels, a.Source = title, keep(a.Labels, 200, "alertname", "severity"), ""
	}
	// an alert that was over and comes back is news again
	c.Known = slices.DeleteFunc(slices.Clone(c.Known), func(f string) bool {
		return !slices.ContainsFunc(sorted, func(a alert) bool { return a.firing() && a.Fingerprint == f })
	})
	c.Labels = n.GroupLabels
	c.missing = 0
	for _, a := range sorted {
		if c.Start.IsZero() || a.Start.Before(c.Start) {
			c.Start = a.Start
		}
	}
}

func keep(m map[string]string, limit int, names ...string) map[string]string {
	out := make(map[string]string, len(names))
	for _, n := range names {
		if v := m[n]; v != "" {
			out[n] = cut(v, limit)
		}
	}
	return out
}

// news returns the critical alerts that were not announced yet.
func (c *card) news() []alert {
	return slices.DeleteFunc(slices.Clone(c.Alerts), func(a alert) bool {
		return !a.firing() || !a.critical() || slices.Contains(c.Known, a.Fingerprint)
	})
}

func (c *card) announced(alerts []alert) {
	for _, a := range alerts {
		c.Known = append(c.Known, a.Fingerprint)
	}
}
