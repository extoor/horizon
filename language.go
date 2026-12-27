package main

import (
	_ "embed"
	"fmt"
	"strings"
	"time"
)

// language holds every text a person sees in Discord.
type language struct {
	since, lasted, more, muted, runbook, dashboard, unmute, mute1, mute8 string
	now, done, past, warning, critical                                   string
	over, added, denied, failed, gone                                    string
	day, hour, minute                                                    string
	slavic                                                               bool // 21, 31 … take the form of 1
	one, few, many                                                       string
	texts                                                                map[string]alertText // by alertname
}

// alertText replaces the English texts that come with the rules.
type alertText struct{ title, hint string }

//go:embed texts/ru.txt
var ruTexts string

func alertTexts(file string) map[string]alertText {
	out := map[string]alertText{}
	for line := range strings.Lines(file) {
		if f := strings.Split(strings.TrimSpace(line), "|"); len(f) == 3 && !strings.HasPrefix(line, "#") {
			out[f[0]] = alertText{f[1], f[2]}
		}
	}
	return out
}

var languages = map[string]*language{
	"en": {since: "%s, since %s", lasted: "Lasted **%s**, %s", more: "… and %d more", muted: "🔕 Muted until %s",
		runbook: "Runbook", dashboard: "Dashboard", unmute: "Unmute", mute1: "Mute 1 h", mute8: "Mute 8 h",
		now: "Now", done: "Over", past: "Over: ", warning: "Warning, silent", critical: "Outage",
		over: "🟢 Over: %s (%s)", added: "🔴 New in this outage: %s", denied: "Only the owner may do this.",
		failed: "Alertmanager did not accept it, see the log of horizon.", gone: "This alert is over already.",
		day: "d", hour: "h", minute: "min", one: "alert", few: "alerts", many: "alerts"},
	"ru": {since: "%s, с %s", lasted: "Длилось **%s**, %s", more: "… и ещё %d", muted: "🔕 Заглушено до %s",
		runbook: "Что делать", dashboard: "Графики", unmute: "Включить", mute1: "На 1 ч", mute8: "На 8 ч",
		now: "Сейчас", done: "Уже прошло", past: "Прошло: ", warning: "Предупреждение, без звука", critical: "Авария",
		over: "🟢 Закончилось: %s (%s)", added: "🔴 Новое в этом сбое: %s", denied: "Это может только владелец.",
		failed: "Alertmanager не принял запрос, подробности в логе horizon.", gone: "Этот алерт уже закончился.",
		day: "д", hour: "ч", minute: "мин", slavic: true, one: "алерт", few: "алерта", many: "алертов", texts: alertTexts(ruTexts)},
}

func (l *language) alerts(n int) string {
	word := l.many
	switch {
	case n == 1 || l.slavic && n%10 == 1 && n%100 != 11:
		word = l.one
	case n%10 >= 2 && n%10 <= 4 && (n%100 < 12 || n%100 > 14):
		word = l.few
	}
	return fmt.Sprintf("%d %s", n, word)
}

func (l *language) duration(d time.Duration) string {
	m := max(int(d.Round(time.Minute).Minutes()), 1)
	var out []string
	for _, u := range []struct {
		n    int
		name string
	}{{m / 1440, l.day}, {m / 60 % 24, l.hour}, {m % 60, l.minute}} {
		if u.n > 0 {
			out = append(out, fmt.Sprintf("%d %s", u.n, u.name))
		}
	}
	return strings.Join(out, " ")
}
