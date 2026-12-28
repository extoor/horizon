package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type chat interface {
	send(ctx context.Context, channel string, m message) (string, error)
	edit(ctx context.Context, channel, id string, m message) error
	remove(ctx context.Context, channel, id string) error
	answer(ctx context.Context, i interaction, s string) error
	whisper(ctx context.Context, i interaction, s string) error
}

type service struct {
	chat              chat
	am                *alertmanager
	store             store
	lang              *language
	now               func() time.Time
	critical, warning string   // channels
	owners            []string // who may use the buttons; the first one is called when something is critical
	secret            string   // Alertmanager has to send it

	mu    sync.Mutex // one change at a time: the order of the messages is the order of the events
	cards []*card

	open             atomic.Int64 // cards; /metrics must not wait for mu
	received, failed atomic.Int64
	lastSent         atomic.Int64
}

func (s *service) owner() string {
	if len(s.owners) == 0 {
		return ""
	}
	return s.owners[0]
}

func (s *service) find(match func(*card) bool) *card {
	if i := slices.IndexFunc(s.cards, match); i >= 0 {
		return s.cards[i]
	}
	return nil
}

// notify brings Discord in line with one notification. An error makes Alertmanager send it again.
func (s *service) notify(ctx context.Context, n notification) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(func(c *card) bool { return c.open() && c.Key == n.GroupKey })
	if n.Status != "firing" {
		if c == nil {
			return nil // shown as over already, or never seen
		}
		return s.finish(ctx, c, &n)
	}
	critical := slices.ContainsFunc(n.Alerts, func(a alert) bool { return a.firing() && a.critical() })
	if c != nil && critical && !c.Critical { // it got worse: a new message in the loud channel instead of a silent edit
		if err := s.chat.remove(ctx, c.Channel, c.Message); err != nil && !isStatus(err, http.StatusNotFound) {
			slog.Warn("old message stays", "card", c.ID, "err", err)
		}
		s.cards = slices.DeleteFunc(s.cards, func(x *card) bool { return x == c })
		c = nil
	}
	if c == nil {
		c = &card{ID: rand.Text()[:12], Key: n.GroupKey, Critical: critical, Channel: s.warning}
		if critical {
			c.Channel = s.critical
		}
		c.update(n)
		if err := s.post(ctx, c); err != nil {
			return err
		}
		s.cards = append(s.cards, c)
		slog.Info("card sent", "card", c.ID, "critical", c.Critical, "alerts", c.Total, "title", c.Alerts[0].title(s.lang))
		return s.keep(ctx)
	}
	c.update(n)
	if err := s.redraw(ctx, c); err != nil {
		return err
	}
	if news := c.news(); len(news) > 0 { // an edit makes no sound
		titles := make([]string, 0, len(news))
		for _, a := range news {
			titles = append(titles, plain(a.title(s.lang), 150))
		}
		if _, err := s.chat.send(ctx, c.Channel, note(cut(fmt.Sprintf(s.lang.added, strings.Join(titles, "; ")), 1500), s.owner(), red)); err != nil {
			return err
		}
		c.announced(news)
	}
	return s.keep(ctx)
}

func (s *service) post(ctx context.Context, c *card) error {
	mention := ""
	if c.Critical {
		mention = s.owner()
	}
	id, err := s.chat.send(ctx, c.Channel, render(c, s.lang, s.now(), mention))
	if err != nil {
		return err
	}
	c.Message = id
	c.announced(c.news())
	return nil
}

func (s *service) redraw(ctx context.Context, c *card) error {
	err := s.chat.edit(ctx, c.Channel, c.Message, render(c, s.lang, s.now(), ""))
	if isStatus(err, http.StatusNotFound) { // somebody deleted the message
		if !c.open() {
			return nil
		}
		return s.post(ctx, c)
	}
	return err
}

// refresh draws the open cards again after a start: a new version may show them in another way.
func (s *service) refresh(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.cards {
		if c.open() {
			s.log(s.redraw(ctx, c))
		}
	}
	s.log(s.keep(ctx))
}

func (s *service) finish(ctx context.Context, c *card, n *notification) error {
	before := *c
	if n != nil {
		c.update(*n)
		for _, a := range n.Alerts {
			if a.End.After(c.End) {
				c.End = a.End
			}
		}
	}
	if c.End.IsZero() || c.End.After(s.now()) {
		c.End = s.now()
	}
	if err := s.redraw(ctx, c); err != nil {
		*c = before // still open: the next try starts from the same state
		return err
	}
	slog.Info("card closed", "card", c.ID, "lasted", c.End.Sub(c.Start).Round(time.Second))
	if c.Critical {
		over := fmt.Sprintf(s.lang.over, plain(c.Alerts[0].title(s.lang), 200), s.lang.duration(c.End.Sub(c.Start)))
		if _, err := s.chat.send(ctx, c.Channel, note(over, "", green)); err != nil {
			slog.Warn("closing note not sent", "card", c.ID, "err", err)
		}
	}
	c.Alerts, c.Known = nil, nil // a closed card is never drawn again
	return s.keep(ctx)
}

func (s *service) count() {
	n := 0
	for _, c := range s.cards {
		if c.open() {
			n++
		}
	}
	s.open.Store(int64(n))
}

// keep drops old closed cards and saves the rest. A lost save costs a doubled card after a restart, not an alert.
func (s *service) keep(ctx context.Context) error {
	closed := 0
	for i := len(s.cards) - 1; i >= 0; i-- {
		if c := s.cards[i]; !c.open() {
			if closed++; closed > maxClosed || s.now().Sub(c.End) > keepFor {
				s.cards = slices.Delete(s.cards, i, i+1)
			}
		}
	}
	s.count()
	if err := s.store.save(ctx, s.cards); err != nil {
		slog.Error("state not saved", "err", err)
	}
	return nil
}

// goneAfter rounds without its alerts a card is closed: Alertmanager says nothing about the end of a muted alert, and right
// after its own restart it knows no alerts at all.
const goneAfter = 5

// review closes cards whose end was never reported and lifts the mark of silences that ran out.
func (s *service) review(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.find((*card).open) == nil {
		return nil
	}
	active, err := s.am.active(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, c := range slices.Clone(s.cards) {
		if !c.open() {
			continue
		}
		if slices.ContainsFunc(c.Alerts, func(a alert) bool { return a.firing() && active[a.Fingerprint] }) {
			c.missing = 0
		} else if c.missing++; c.missing >= goneAfter {
			errs = append(errs, s.finish(ctx, c, nil))
			continue
		}
		if c.Silence != "" && !c.Until.After(s.now()) {
			old := *c
			c.Silence, c.Until = "", time.Time{}
			if err := s.redraw(ctx, c); err != nil {
				*c = old
				errs = append(errs, err)
				continue
			}
			errs = append(errs, s.keep(ctx))
		}
	}
	return errors.Join(errs...)
}

var muteFor = map[string]time.Duration{"mute1h": time.Hour, "mute8h": 8 * time.Hour}

func (s *service) click(ctx context.Context, i interaction) {
	user := i.Member.User.ID
	if user == "" || !slices.Contains(s.owners, user) {
		slog.Warn("click refused", "user", user)
		s.log(s.chat.answer(ctx, i, s.lang.denied))
		return
	}
	s.log(s.chat.answer(ctx, i, ""))
	action, id, _ := strings.Cut(i.Data.CustomID, ":")
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.find(func(c *card) bool { return c.ID == id && c.open() })
	if c == nil {
		s.log(s.chat.whisper(ctx, i, s.lang.gone))
		return
	}
	var err error
	if d, ok := muteFor[action]; ok {
		if c.Silence != "" {
			return // a second click on a button that is being redrawn
		}
		var silence string
		until := s.now().Add(d)
		if silence, err = s.am.mute(ctx, c, s.now(), until, "discord:"+user); err == nil {
			c.Silence, c.Until = silence, until
		}
	} else if action == "unmute" && c.Silence != "" {
		if err = s.am.unmute(ctx, c.Silence); err == nil {
			c.Silence, c.Until = "", time.Time{}
		}
	} else {
		return
	}
	if err != nil {
		slog.Error("silence not changed", "card", c.ID, "action", action, "err", err)
		s.log(s.chat.whisper(ctx, i, s.lang.failed))
		return
	}
	slog.Info("silence changed", "card", c.ID, "action", action, "user", user)
	s.log(s.redraw(ctx, c))
	s.log(s.keep(ctx))
}

func (s *service) log(err error) {
	if err != nil {
		slog.Warn("discord", "err", err)
	}
}

const maxNotification = 4 << 20

func (s *service) receive(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+s.secret)) != 1 {
		slog.Warn("notification refused: wrong token", "from", r.RemoteAddr)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var n notification
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxNotification)).Decode(&n); err != nil || n.GroupKey == "" || len(n.Alerts) == 0 {
		slog.Warn("bad notification", "err", err)
		http.Error(w, "bad notification", http.StatusBadRequest)
		return
	}
	s.received.Add(1)
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	if err := s.notify(ctx, n); err != nil {
		s.failed.Add(1)
		slog.Error("notification not delivered, Alertmanager will send it again", "err", err)
		http.Error(w, "not delivered", http.StatusBadGateway)
		return
	}
	s.lastSent.Store(s.now().Unix())
}
