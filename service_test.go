package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// world plays Discord and Alertmanager.
type world struct {
	t        *testing.T
	s        *service
	d        *discord
	clock    time.Time
	log      []string // what reached Discord and Alertmanager
	last     message
	bodies   []string
	fail     int // answer the next Discord message with this status
	active   []string
	silences int
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, clock: time.Date(2026, 1, 2, 14, 0, 0, 0, time.UTC)}
	srv := httptest.NewServer(http.HandlerFunc(w.serve))
	t.Cleanup(srv.Close)
	w.d = &discord{api: srv.URL, token: "TOKEN", http: srv.Client()}
	w.s = &service{chat: w.d, am: &alertmanager{address: srv.URL, http: srv.Client()}, store: memory{}, lang: languages["en"],
		now: func() time.Time { return w.clock }, critical: "loud", warning: "quiet", owners: []string{"7"}, secret: "hook"}
	return w
}

func (w *world) serve(rw http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/")
	if strings.HasPrefix(p, "channels/") {
		if r.Header.Get("Authorization") != "Bot TOKEN" {
			w.t.Error("no bot token")
		}
		if w.fail != 0 {
			rw.WriteHeader(w.fail)
			w.fail = 0
			return
		}
	}
	body := new(bytes.Buffer)
	_, _ = body.ReadFrom(r.Body)
	w.log = append(w.log, r.Method+" "+p)
	w.bodies = append(w.bodies, body.String())
	switch {
	case strings.HasPrefix(p, "channels/") && r.Method != http.MethodDelete:
		w.last = message{}
		if err := json.Unmarshal(body.Bytes(), &w.last); err != nil {
			w.t.Error(err)
		}
		fmt.Fprintf(rw, `{"id":"m%d"}`, len(w.log))
	case p == "api/v2/alerts":
		list := []map[string]string{}
		for _, f := range w.active {
			list = append(list, map[string]string{"fingerprint": f})
		}
		_ = json.NewEncoder(rw).Encode(list)
	case p == "api/v2/silences":
		w.silences++
		fmt.Fprintf(rw, `{"silenceID":"s%d"}`, w.silences)
	}
}

func (w *world) expect(want ...string) {
	w.t.Helper()
	if fmt.Sprint(w.log) != fmt.Sprint(want) {
		w.t.Fatalf("got  %v\nwant %v", w.log, want)
	}
	w.log = nil
}

func (w *world) text() string {
	b, _ := json.Marshal(w.last)
	return string(b)
}

func (w *world) contains(parts ...string) {
	w.t.Helper()
	for _, p := range parts {
		if !strings.Contains(w.text(), p) {
			w.t.Fatalf("no %q in %s", p, w.text())
		}
	}
}

func (w *world) alert(id, severity, status string) alert {
	a := alert{Status: status, Labels: map[string]string{"alertname": "Alert" + id, "severity": severity}, Fingerprint: id,
		Annotations: map[string]string{"summary": "summary " + id}, Start: w.clock}
	if status == "resolved" {
		a.Start, a.End = w.clock.Add(-108*time.Minute), w.clock
	}
	return a
}

func (w *world) notify(status string, alerts ...alert) error {
	return w.s.notify(context.Background(), notification{GroupKey: "g", Status: status, GroupLabels: map[string]string{"alertname": "X"}, Alerts: alerts})
}

func (w *world) must(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) click(user, id string) {
	i := interaction{ID: "i", Application: "app", Token: "tok", Type: interactionButton}
	i.Member.User.ID, i.Data.CustomID = user, id
	w.s.click(context.Background(), i)
}

const answered = "POST interactions/i/tok/callback"

func TestOutageIsOneMessage(t *testing.T) {
	w := newWorld(t)
	w.must(w.notify("firing", w.alert("a", "critical", "firing")))
	w.expect("POST channels/loud/messages")
	w.contains(`## 🔴 summary a`, `"users":["7"]`, fmt.Sprint(red), "mute1h:")
	w.must(w.notify("firing", w.alert("a", "critical", "firing"))) // the repeat of Alertmanager: no new message, no call
	w.expect("PATCH channels/loud/messages/m1")
	if strings.Contains(w.text(), "users") {
		t.Fatal("an edit calls somebody")
	}
	w.must(w.notify("firing", w.alert("a", "critical", "firing"), w.alert("b", "critical", "firing"))) // it grew: edit and call
	w.expect("PATCH channels/loud/messages/m1", "POST channels/loud/messages")
	w.contains("New in this outage: summary b", `"users":["7"]`, fmt.Sprintf(`"accent_color":%d`, red))
	w.must(w.notify("resolved", w.alert("a", "critical", "resolved"), w.alert("b", "critical", "resolved")))
	w.expect("PATCH channels/loud/messages/m1", "POST channels/loud/messages")
	w.contains("Over: summary a (1 h 48 min)", fmt.Sprintf(`"accent_color":%d`, green))
	if !strings.Contains(w.bodies[len(w.bodies)-2], fmt.Sprint(green)) || strings.Contains(w.bodies[len(w.bodies)-2], "mute") {
		t.Fatal("the closed card is not green or still has buttons")
	}
	w.must(w.notify("resolved", w.alert("a", "critical", "resolved"))) // late repeat
	w.expect()
	w.must(w.notify("firing", w.alert("a", "critical", "firing"))) // the next outage is a new card
	w.expect("POST channels/loud/messages")
}

func TestReturningAlertCallsAgain(t *testing.T) {
	w := newWorld(t)
	a, b := w.alert("a", "critical", "firing"), w.alert("b", "critical", "firing")
	w.must(w.notify("firing", a, b))
	w.must(w.notify("firing", a, w.alert("b", "critical", "resolved")))
	w.expect("POST channels/loud/messages", "PATCH channels/loud/messages/m1")
	w.must(w.notify("firing", a, b))
	w.expect("PATCH channels/loud/messages/m1", "POST channels/loud/messages")
}

func TestConfigMap(t *testing.T) {
	var saved string
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sa" {
			t.Error("no token")
		}
		if r.Method == http.MethodPatch {
			if r.Header.Get("Content-Type") != "application/merge-patch+json" {
				t.Error(r.Header.Get("Content-Type"))
			}
			b := new(bytes.Buffer)
			_, _ = b.ReadFrom(r.Body)
			saved = b.String()
		}
		fmt.Fprint(rw, cmp.Or(saved, "{}"))
	}))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("sa\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &configMap{address: srv.URL, tokenFile: file, http: srv.Client()}
	if cards, err := s.load(context.Background()); err != nil || cards != nil {
		t.Fatal(cards, err) // the empty one of the chart
	}
	if err := s.save(context.Background(), []*card{{ID: "x", Key: "g", Message: "m"}}); err != nil {
		t.Fatal(err)
	}
	if cards, err := s.load(context.Background()); err != nil || len(cards) != 1 || cards[0].Message != "m" || !cards[0].open() {
		t.Fatal(cards, err)
	}
}

func TestStateFile(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	f := stateFile(filepath.Join(dir, "cards.json"))
	if cards, err := f.load(ctx); err != nil || len(cards) != 0 {
		t.Fatal(cards, err) // the first start
	}
	for _, m := range []string{"old", "new"} {
		if err := f.save(ctx, []*card{{ID: "x", Message: m}}); err != nil {
			t.Fatal(err)
		}
	}
	if cards, err := f.load(ctx); err != nil || len(cards) != 1 || cards[0].Message != "new" || !cards[0].open() {
		t.Fatal(cards, err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Error("temporary files stay:", left)
	}
	if i, err := os.Stat(string(f)); err != nil || i.Mode().Perm() != 0o600 {
		t.Error(i.Mode(), err)
	}
	if err := os.WriteFile(string(f), []byte("[{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.load(ctx); err == nil {
		t.Error("a broken file must stop the start, not lose the cards")
	}
	if _, err := stateFile(filepath.Join(dir, "missing", "cards.json")).load(ctx); err == nil {
		t.Error("a folder that cannot be written has to show at the start")
	}
}

func TestHealthy(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			t.Error(r.URL.Path)
		}
		rw.WriteHeader(status)
	}))
	listen := srv.URL[strings.LastIndex(srv.URL, ":"):] // like ":8080"
	if err := healthy(listen); err != nil {
		t.Error(err)
	}
	status = http.StatusInternalServerError
	if healthy(listen) == nil {
		t.Error("an error is not healthy")
	}
	srv.Close()
	if healthy(listen) == nil {
		t.Error("nobody answers")
	}
}

func TestRefreshAndLongOutage(t *testing.T) {
	w := newWorld(t)
	a := w.alert("a", "warning", "firing")
	a.Labels["pod"], a.Labels["namespace"] = "web-0", "shop"
	b := a
	b.Fingerprint = "b" // the same thing reported twice is one line
	w.must(w.notify("firing", a, b))
	if n := strings.Count(w.text(), "`web-0`"); n != 1 {
		t.Fatal("lines:", n, w.text())
	}
	w.contains(":t\\u003e")
	w.log, w.clock = nil, w.clock.Add(30*time.Hour)
	w.s.refresh(context.Background())
	w.expect("PATCH channels/quiet/messages/m1")
	w.contains(":f\\u003e") // days later the time needs its date
}

func TestWarningIsSilentAndMovesWhenWorse(t *testing.T) {
	w := newWorld(t)
	w.must(w.notify("firing", w.alert("a", "warning", "firing")))
	w.expect("POST channels/quiet/messages")
	if w.last.Flags&flagSilent == 0 || strings.Contains(w.text(), "users") {
		t.Fatal("a warning must be silent")
	}
	w.must(w.notify("firing", w.alert("a", "warning", "firing"), w.alert("b", "critical", "firing")))
	w.expect("DELETE channels/quiet/messages/m1", "POST channels/loud/messages")
	w.contains("🔴 summary b")
}

func TestFailuresAreRepeated(t *testing.T) {
	w := newWorld(t)
	w.fail = 500
	if w.notify("firing", w.alert("a", "critical", "firing")) == nil {
		t.Fatal("a lost message must be an error, else Alertmanager does not repeat it")
	}
	w.must(w.notify("firing", w.alert("a", "critical", "firing")))
	w.expect("POST channels/loud/messages")
	w.fail = 500
	if w.notify("resolved", w.alert("a", "critical", "resolved")) == nil || !w.s.cards[0].open() {
		t.Fatal("the card must stay open until Discord has the end")
	}
	w.must(w.notify("resolved", w.alert("a", "critical", "resolved")))
	w.expect("PATCH channels/loud/messages/m1", "POST channels/loud/messages")
	w.must(w.notify("firing", w.alert("a", "critical", "firing")))
	w.log, w.fail = nil, 404 // the message was deleted by hand
	w.must(w.notify("firing", w.alert("a", "critical", "firing")))
	w.expect("POST channels/loud/messages")
}

func TestButtons(t *testing.T) {
	w := newWorld(t)
	w.must(w.notify("firing", w.alert("a", "critical", "firing")))
	w.log = nil
	id := w.s.cards[0].ID
	w.click("8", "mute1h:"+id)
	w.expect(answered)
	if !strings.Contains(w.bodies[len(w.bodies)-1], "Only the owner") {
		t.Fatal("a stranger got no refusal")
	}
	w.click("7", "mute1h:"+id)
	w.expect(answered, "POST api/v2/silences", "PATCH channels/loud/messages/m1")
	if b := w.bodies[len(w.bodies)-2]; !strings.Contains(b, `"value":"X"`) || !strings.Contains(b, "2026-01-02T15:00:00Z") {
		t.Fatal(b)
	}
	w.contains("Muted until", "unmute:"+id)
	w.click("7", "mute1h:"+id) // a double click makes no second silence
	w.expect(answered)
	w.click("7", "unmute:"+id)
	w.expect(answered, "DELETE api/v2/silence/s1", "PATCH channels/loud/messages/m1")
	w.click("7", "mute1h:gone")
	w.expect(answered, "POST webhooks/app/tok")
	w.click("7", "nonsense:"+id)
	w.expect(answered)
}

func TestReview(t *testing.T) {
	w := newWorld(t)
	w.must(w.s.review(context.Background())) // idle: asks nobody
	w.expect()
	w.must(w.notify("firing", w.alert("a", "critical", "firing")))
	w.click("7", "mute1h:"+w.s.cards[0].ID)
	w.active, w.log = []string{"a"}, nil
	w.clock = w.clock.Add(time.Hour)
	w.must(w.s.review(context.Background()))
	w.expect("GET api/v2/alerts", "PATCH channels/loud/messages/m1") // the silence ran out
	w.contains("mute1h:")
	w.active = nil
	for range goneAfter - 1 {
		w.must(w.s.review(context.Background()))
	}
	if !w.s.cards[0].open() {
		t.Fatal("closed too early: Alertmanager may just have started")
	}
	w.must(w.s.review(context.Background()))
	if w.s.cards[0].open() {
		t.Fatal("still open")
	}
}

func TestReceiveNeedsToken(t *testing.T) {
	w := newWorld(t)
	good, _ := json.Marshal(notification{GroupKey: "g", Status: "firing", Alerts: []alert{w.alert("a", "critical", "firing")}})
	for _, c := range []struct {
		auth, body string
		want       int
	}{{"", string(good), 401}, {"Bearer wrong", string(good), 401}, {"Bearer hook", "{", 400}, {"Bearer hook", "{}", 400}, {"Bearer hook", string(good), 200}} {
		r := httptest.NewRequest(http.MethodPost, "/alerts", strings.NewReader(c.body))
		r.Header.Set("Authorization", c.auth)
		rec := httptest.NewRecorder()
		w.s.receive(rec, r)
		if rec.Code != c.want {
			t.Errorf("%q: %d, want %d", c.auth, rec.Code, c.want)
		}
	}
}

func TestRenderIsSafeAndSmall(t *testing.T) {
	w := newWorld(t)
	evil := "@everyone <@1> **x** [a](http://b)\n# head " + strings.Repeat("ш", 5000)
	marks := strings.Repeat("_*", 2500) // every character gets a backslash
	big := func(severity, report, s string) *card {
		c := &card{ID: "id", Critical: severity == "critical"}
		var list []alert
		for i := range 100 {
			a := w.alert(fmt.Sprint(i), severity, "firing")
			a.Labels["namespace"], a.Labels["pod"] = "ns", fmt.Sprint(strings.Repeat("p", 120), i)
			a.Annotations = map[string]string{"summary": fmt.Sprint(i, s), "description": s, "report": report, "runbook_url": "javascript:alert(1)", "dashboard_url": "https://example.org/d"}
			list = append(list, a)
		}
		c.update(notification{Alerts: list})
		return c
	}
	c := big("critical", "", evil)
	cards := []*card{c, big("info", "", evil), big("info", evil, evil), big("critical", "", marks), big("info", "", marks), big("info", marks, marks)}
	for i := range 2 * len(cards) {
		l := languages[[]string{"en", "ru"}[i%2]]
		m := render(cards[i/2], l, w.clock, "7")
		total := 0
		var walk func([]component)
		walk = func(cs []component) {
			for _, x := range cs {
				total += len([]rune(x.Content))
				if strings.Contains(x.Content, "@everyone") || strings.Contains(x.Content, "<@1>") || strings.Contains(x.Content, "**x**") || strings.Contains(x.Content, "\n# ") {
					t.Fatalf("not escaped: %.200s", x.Content)
				}
				if strings.HasPrefix(x.URL, "javascript") {
					t.Fatal("bad link")
				}
				walk(x.Components)
			}
		}
		walk(m.Components)
		if total > 4000 { // the limit of Discord for one message
			t.Fatal("too long:", i/2, total)
		}
	}
	b, _ := json.Marshal([]*card{c})
	if len(b)*20 > 1<<20 { // room for 20 of the largest outages at once in a ConfigMap
		t.Fatal("state too big: ", len(b))
	}
}

func TestInfoListsEverything(t *testing.T) {
	w := newWorld(t)
	list := make([]alert, 22)
	for i := range list {
		list[i] = w.alert(fmt.Sprintf("%02d", 21-i), "info", "firing")
		list[i].Labels["instance"] = "host"
	}
	w.must(w.notify("firing", list...))
	w.expect("POST channels/quiet/messages")
	w.contains("summary 00", "summary 21", fmt.Sprint(blue), "mute1h:")
	if strings.Contains(w.text(), "more") {
		t.Fatal("a card for information hides alerts")
	}
}

func TestReport(t *testing.T) {
	w := newWorld(t)
	make22 := func(status string) []alert {
		list := make([]alert, 22)
		for i := range list {
			list[i] = w.alert(fmt.Sprintf("%02d", 21-i), "info", status)
			list[i].Labels["instance"], list[i].Annotations["report"] = "host", "Daily backups"
		}
		return list
	}
	w.must(w.notify("firing", make22("firing")...))
	w.expect("POST channels/quiet/messages")
	w.contains("## 🔵 Daily backups", `• summary 00\n• summary 01\n`, "• summary 21", fmt.Sprint(blue))
	before := w.text()
	for _, s := range []string{"more", "mute1h", "`host`"} {
		if strings.Contains(before, s) {
			t.Fatalf("%q in a report", s)
		}
	}
	w.must(w.notify("resolved", make22("resolved")...)) // its end is no news: the card stays as it is, no second message
	w.expect("PATCH channels/quiet/messages/m1")
	w.contains("## 🔵 Daily backups", "• summary 21", fmt.Sprint(blue))
	if strings.Contains(w.text(), "Over") {
		t.Fatal("a report is over")
	}
}

func TestTexts(t *testing.T) {
	lines := 0
	for line := range strings.Lines(ruTexts) {
		if strings.HasPrefix(line, "#") {
			continue
		}
		lines++
		f := strings.Split(strings.TrimSpace(line), "|")
		if len(f) != 3 || f[0] == "" || f[1] == "" || len([]rune(f[1])) > 90 || strings.HasSuffix(f[1], ".") || f[2] != "" && !strings.HasSuffix(f[2], ".") {
			t.Errorf("bad line: %s", line)
		}
	}
	if len(languages["ru"].texts) != lines || lines < 100 {
		t.Error("an alert is there twice or is lost:", len(languages["ru"].texts), lines)
	}
	w := newWorld(t)
	w.s.lang = languages["ru"]
	a := w.alert("a", "critical", "firing")
	a.Labels["alertname"], a.Labels["node"], a.Annotations["description"] = "NodeDown", "worker-3", "worker-3 is gone for 5 min"
	w.must(w.notify("firing", a))
	w.contains("## 🔴 Нода не отвечает", "Она зависла", `-# Авария · worker-3 is gone for 5 min`)
}

func TestTitleNamesTheObject(t *testing.T) {
	const ksm = "prometheus-kube-state-metrics-abc"
	for _, c := range []struct {
		summary, want string
		labels        map[string]string
	}{
		{"Certificate is not Ready", "Certificate is not Ready · shop/tls", map[string]string{"namespace": "shop", "certificate": "tls"}},
		{"Job failed to complete.", "Job failed to complete · shop/backup-1", map[string]string{"namespace": "shop", "job_name": "backup-1", "pod": ksm, "instance": "10.0.0.1:8080"}},
		{"Host is running out of memory.", "Host is running out of memory · worker-1", map[string]string{"instance": "worker-1", "job": "node-exporter"}},
		{"Node worker-3 does not answer", "Node worker-3 does not answer", map[string]string{"node": "worker-3"}},
		{"System saturated.", "System saturated · worker-1", map[string]string{"namespace": "monitoring", "pod": "node-exporter-x", "node": "worker-1", "instance": "10.0.0.1:9100"}},
		{"System saturated.", "System saturated · 10.0.0.1", map[string]string{"namespace": "monitoring", "pod": "node-exporter-x", "instance": "10.0.0.1:9100"}},
		{"Pod is crash looping.", "Pod is crash looping · shop/web-0", map[string]string{"namespace": "shop", "pod": "web-0"}},
		{"Something broke.", "Something broke", map[string]string{"namespace": "shop", "pod": ksm, "instance": "10.0.0.1:8080", "service": "ksm"}},
		{"Probe failed.", "Probe failed · https://example.org", map[string]string{"instance": "https://example.org/", "job": "blackbox"}},
		{"Probe failed.", "Probe failed · https://example.org:8443/login", map[string]string{"instance": "https://example.org:8443/login"}},
		{"Targets are unreachable.", "Targets are unreachable · shop/web", map[string]string{"namespace": "shop", "job": "web", "service": "web"}},
	} {
		n := &card{}
		n.update(notification{Alerts: []alert{{Status: "firing", Labels: c.labels, Annotations: map[string]string{"summary": c.summary}}}})
		if got := n.Alerts[0].title(languages["en"]); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}

func TestLoudCardSaysItsNameOnce(t *testing.T) {
	w := newWorld(t)
	c := &card{ID: "id", Critical: true}
	a := w.alert("1", "critical", "firing")
	a.Annotations = map[string]string{"summary": "Node is down"}
	c.update(notification{Alerts: []alert{a}})
	m := render(c, languages["en"], w.clock, "7")
	b, _ := json.Marshal(m.Components)
	if len(m.Components) != 1 || !strings.HasPrefix(m.Components[0].Components[0].Content, "## 🔴 Node is down") {
		t.Errorf("the card must start with the name: %s", b)
	}
	if n := strings.Count(string(b), "Node is down"); n != 1 {
		t.Error("name shown", n, "times")
	}
	if n := strings.Count(string(b), `\u003c@7\u003e`); n != 1 || !slices.Equal(m.Mentions.Users, []string{"7"}) {
		t.Error("mentions:", n, m.Mentions.Users)
	}
}

func TestLanguage(t *testing.T) {
	ru, en := languages["ru"], languages["en"]
	if ru.duration(108*time.Minute) != "1 ч 48 мин" || en.duration(49*time.Hour) != "2 d 1 h" || en.duration(0) != "1 min" {
		t.Error("words")
	}
}

func TestErrorsHideTheAddress(t *testing.T) {
	d := &discord{api: "http://127.0.0.1:1", http: &http.Client{Timeout: time.Second}}
	err := d.answer(context.Background(), interaction{ID: "i", Token: "SECRET"}, "")
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatal(err)
	}
}

func TestGateway(t *testing.T) {
	beats := make(chan string, 10)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gateway" {
			fmt.Fprintf(rw, `{"url":"ws%s"}`, strings.TrimPrefix(srv.URL, "http"))
			return
		}
		ws, err := websocket.Accept(rw, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer ws.CloseNow()
		ctx := r.Context()
		_ = wsjson.Write(ctx, ws, map[string]any{"op": opHello, "d": map[string]any{"heartbeat_interval": 1000}})
		var id struct {
			Op   int `json:"op"`
			Data struct {
				Token   string `json:"token"`
				Intents int    `json:"intents"`
			} `json:"d"`
		}
		if err := wsjson.Read(ctx, ws, &id); err != nil || id.Op != opIdentify || id.Data.Token != "TOKEN" || id.Data.Intents != 0 {
			t.Error("identify", err, id.Op)
		}
		_ = wsjson.Write(ctx, ws, map[string]any{"op": opEvent, "s": 1, "t": "READY", "d": map[string]any{}})
		_ = wsjson.Write(ctx, ws, map[string]any{"op": opEvent, "s": 2, "t": "INTERACTION_CREATE", "d": map[string]any{
			"id": "1", "token": "t", "type": 3, "data": map[string]string{"custom_id": "mute1h:x"}, "member": map[string]any{"user": map[string]string{"id": "7"}}}})
		var beat struct {
			Op  int  `json:"op"`
			Seq *int `json:"d"`
		}
		if err := wsjson.Read(ctx, ws, &beat); err == nil && beat.Seq != nil {
			beats <- fmt.Sprint(beat.Op, " ", *beat.Seq)
		}
		_ = wsjson.Write(ctx, ws, map[string]any{"op": opReconnect})
		<-ctx.Done()
	}))
	defer srv.Close()
	d := &discord{api: srv.URL, token: "TOKEN", http: srv.Client()}
	clicks := make(chan interaction, 1)
	err := d.session(context.Background(), func(i interaction) { clicks <- i })
	if err == nil || !strings.Contains(err.Error(), "connect again") {
		t.Fatal(err)
	}
	if i := <-clicks; i.Member.User.ID != "7" || i.Data.CustomID != "mute1h:x" {
		t.Fatal(i)
	}
	if b := <-beats; b != "1 2" {
		t.Fatal("heartbeat", b)
	}
	if d.connected.Load() {
		t.Fatal("still marked as connected")
	}
}
