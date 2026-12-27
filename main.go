// horizon shows the alerts of Alertmanager as cards in Discord: one message per outage, with buttons that mute it.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

var version = "dev"

func env(name, def string) string { return cmp.Or(os.Getenv(name), def) }

func secret(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	v := strings.TrimSpace(string(b))
	if v == "" {
		return "", fmt.Errorf("%s is empty", path)
	}
	return v, nil
}

func main() {
	var o options
	flag.StringVar(&o.listen, "listen", ":8080", "address of /alerts, /metrics, /healthz and /readyz")
	flag.StringVar(&o.critical, "critical-channel", env("HORIZON_CRITICAL_CHANNEL", ""), "Discord channel ID for severity=critical")
	flag.StringVar(&o.warning, "warning-channel", env("HORIZON_WARNING_CHANNEL", ""), "Discord channel ID for the rest (default: the critical one)")
	flag.StringVar(&o.owners, "owners", env("HORIZON_OWNERS", ""), "Discord user IDs that may use the buttons, comma separated; the first one is called (default: the owner of the server)")
	flag.StringVar(&o.alertmanager, "alertmanager", env("HORIZON_ALERTMANAGER", "http://alertmanager-operated:9093"), "address of Alertmanager")
	flag.StringVar(&o.lang, "lang", env("HORIZON_LANG", "en"), "language of the cards: en, ru")
	flag.StringVar(&o.botToken, "bot-token-file", "/etc/horizon/bot-token", "file with the token of the bot")
	flag.StringVar(&o.webhookToken, "webhook-token-file", "/etc/horizon/webhook-token", "file with the token Alertmanager sends")
	flag.StringVar(&o.namespace, "namespace", env("POD_NAMESPACE", ""), "namespace of the state")
	flag.StringVar(&o.state, "state", env("HORIZON_STATE", ""), "ConfigMap that keeps the open cards; empty: in memory only")
	flag.StringVar(&o.stateFile, "state-file", env("HORIZON_STATE_FILE", ""), "file that keeps the open cards outside Kubernetes")
	check := flag.Bool("healthcheck", false, "ask the running horizon whether it is healthy, for docker")
	level := flag.String("log-level", env("HORIZON_LOG_LEVEL", "info"), "debug, info, warn, error")
	showVersion := flag.Bool("version", false, "print the version")
	flag.Parse()
	if *showVersion {
		fmt.Println("horizon", version)
		return
	}
	if *check {
		if err := healthy(o.listen); err != nil {
			fmt.Fprintln(os.Stderr, "not healthy:", err)
			os.Exit(1)
		}
		return
	}
	var lv slog.Level
	if err := lv.UnmarshalText([]byte(*level)); err != nil {
		fmt.Fprintln(os.Stderr, "bad --log-level:", err)
		os.Exit(2)
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lv})))
	if err := run(o); err != nil {
		slog.Error("stopped", "err", err)
		os.Exit(1)
	}
}

type options struct {
	listen, critical, warning, owners, alertmanager, lang, botToken, webhookToken, namespace, state, stateFile string
}

func healthy(listen string) error {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return call(ctx, http.DefaultClient, http.MethodGet, "http://"+net.JoinHostPort(cmp.Or(host, "127.0.0.1"), port)+"/healthz", "", nil, nil)
}

func run(o options) error {
	if o.critical == "" {
		return errors.New("--critical-channel is needed")
	}
	lang := languages[o.lang]
	if lang == nil {
		return fmt.Errorf("unknown --lang %q", o.lang)
	}
	token, err := secret(o.botToken)
	if err != nil {
		return err
	}
	hook, err := secret(o.webhookToken)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	client := &http.Client{Timeout: 10 * time.Second}
	d := &discord{api: "https://discord.com/api/v10", token: token, http: client}
	s := &service{chat: d, am: &alertmanager{address: strings.TrimSuffix(o.alertmanager, "/"), http: client}, store: memory{}, lang: lang,
		now: time.Now, critical: o.critical, warning: cmp.Or(o.warning, o.critical), secret: hook,
		owners: strings.FieldsFunc(o.owners, func(r rune) bool { return r == ',' || r == ' ' })}
	switch {
	case o.state != "" && o.stateFile != "":
		return errors.New("--state and --state-file exclude each other")
	case o.stateFile != "":
		s.store = stateFile(o.stateFile)
	case o.state != "":
		if s.store, err = newConfigMap(o.namespace, o.state); err != nil {
			return err
		}
	}
	start, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if s.cards, err = s.store.load(start); err != nil {
		return fmt.Errorf("state: %w", err)
	}
	s.count()
	if len(s.owners) == 0 {
		owner, err := d.owner(start, o.critical)
		if err != nil {
			return fmt.Errorf("owner of the server: %w", err)
		}
		s.owners = []string{owner}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /alerts", s.receive)
	ok := func(http.ResponseWriter, *http.Request) {}
	mux.HandleFunc("GET /healthz", ok)
	mux.HandleFunc("GET /readyz", ok)
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) { s.metrics(w, d.connected.Load()) })
	srv := &http.Server{Addr: o.listen, Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute}
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	go d.listen(ctx, func(i interaction) {
		c, done := context.WithTimeout(ctx, 25*time.Second)
		defer done()
		s.click(c, i)
	})
	slog.Info("started", "version", version, "cards", len(s.cards), "lang", o.lang, "state", cmp.Or(o.state, o.stateFile, "memory"))
	redraw, drawn := context.WithTimeout(ctx, 2*time.Minute)
	go func() {
		defer drawn()
		s.refresh(redraw)
	}()
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case err := <-failed:
			return err
		case <-ctx.Done():
			end, done := context.WithTimeout(context.Background(), 20*time.Second)
			defer done()
			return srv.Shutdown(end) // a notification on its way is finished
		case <-t.C:
			c, done := context.WithTimeout(ctx, 30*time.Second)
			if err := s.review(c); err != nil && ctx.Err() == nil {
				slog.Warn("review failed", "err", err)
			}
			done()
		}
	}
}

func (s *service) metrics(w http.ResponseWriter, connected bool) {
	up := 0
	if connected {
		up = 1
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	for _, x := range []struct {
		name, kind, help string
		v                int64
	}{
		{"open_cards", "gauge", "Outages that are going on.", s.open.Load()},
		{"gateway_connected", "gauge", "1 while clicks on buttons arrive.", int64(up)},
		{"notifications_total", "counter", "Notifications from Alertmanager.", s.received.Load()},
		{"notification_errors_total", "counter", "Notifications that did not reach Discord.", s.failed.Load()},
		{"last_delivery_timestamp_seconds", "gauge", "Last notification that reached Discord.", s.lastSent.Load()},
	} {
		fmt.Fprintf(w, "# HELP horizon_%s %s\n# TYPE horizon_%[1]s %[3]s\nhorizon_%[1]s %[4]d\n", x.name, x.help, x.kind, x.v)
	}
}
