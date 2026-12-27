package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

type discord struct {
	api, token string
	http       *http.Client
	connected  atomic.Bool
}

// do repeats a request once after a short rate limit; a longer one is an error, and Alertmanager sends again.
func (d *discord) do(ctx context.Context, method, path string, in, out any) error {
	err := call(ctx, d.http, method, d.api+path, "Bot "+d.token, in, out)
	var e *statusError
	if errors.As(err, &e) && e.After > 0 && e.After <= 5*time.Second {
		select {
		case <-time.After(e.After):
			return call(ctx, d.http, method, d.api+path, "Bot "+d.token, in, out)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return err
}

func (d *discord) send(ctx context.Context, channel string, m message) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	err := d.do(ctx, http.MethodPost, "/channels/"+url.PathEscape(channel)+"/messages", m, &out)
	return out.ID, err
}

func (d *discord) remove(ctx context.Context, channel, id string) error {
	return d.do(ctx, http.MethodDelete, "/channels/"+url.PathEscape(channel)+"/messages/"+url.PathEscape(id), nil, nil)
}

func (d *discord) edit(ctx context.Context, channel, id string, m message) error {
	m.Flags &= flagComponents // the only one of ours that an edit accepts
	return d.do(ctx, http.MethodPatch, "/channels/"+url.PathEscape(channel)+"/messages/"+url.PathEscape(id), m, nil)
}

// owner finds who owns the server of a channel.
func (d *discord) owner(ctx context.Context, channel string) (string, error) {
	var c struct {
		Guild string `json:"guild_id"`
	}
	if err := d.do(ctx, http.MethodGet, "/channels/"+url.PathEscape(channel), nil, &c); err != nil {
		return "", fmt.Errorf("channel %s: %w", channel, err)
	}
	var g struct {
		Owner string `json:"owner_id"`
	}
	err := d.do(ctx, http.MethodGet, "/guilds/"+url.PathEscape(c.Guild), nil, &g)
	return g.Owner, err
}

type interaction struct {
	ID          string `json:"id"`
	Application string `json:"application_id"`
	Token       string `json:"token"`
	Type        int    `json:"type"`
	Data        struct {
		CustomID string `json:"custom_id"`
	} `json:"data"`
	Member struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	} `json:"member"`
}

const interactionButton = 3

// answer replies to a click. "" only confirms it; Discord wants that within 3 seconds, before any work.
func (d *discord) answer(ctx context.Context, i interaction, s string) error {
	reply := map[string]any{"type": 6}
	if s != "" {
		reply = map[string]any{"type": 4, "data": map[string]any{"content": s, "flags": flagEphemeral}}
	}
	return call(ctx, d.http, http.MethodPost, d.api+"/interactions/"+url.PathEscape(i.ID)+"/"+url.PathEscape(i.Token)+"/callback", "", reply, nil)
}

// whisper tells the person who clicked something after the click was confirmed.
func (d *discord) whisper(ctx context.Context, i interaction, s string) error {
	return call(ctx, d.http, http.MethodPost, d.api+"/webhooks/"+url.PathEscape(i.Application)+"/"+url.PathEscape(i.Token), "",
		map[string]any{"content": s, "flags": flagEphemeral}, nil)
}

type frame struct {
	Op   int             `json:"op"`
	Data json.RawMessage `json:"d"`
	Seq  *int64          `json:"s"`
	Type string          `json:"t"`
}

const (
	opEvent, opHeartbeat, opIdentify, opReconnect, opInvalid, opHello, opAck = 0, 1, 2, 7, 9, 10, 11
	minPause, maxPause                                                       = 5 * time.Second, 5 * time.Minute
)

// listen keeps the outgoing connection over which Discord tells about clicks; no port has to be open for it.
func (d *discord) listen(ctx context.Context, handle func(interaction)) {
	pause := minPause
	for ctx.Err() == nil {
		began := time.Now()
		err := d.session(ctx, handle)
		if ctx.Err() != nil {
			return
		}
		if time.Since(began) > 10*time.Minute {
			pause = minPause
		}
		level := slog.LevelInfo // Discord asks for a new connection from time to time
		if pause > minPause {
			level = slog.LevelWarn
		}
		slog.Log(ctx, level, "gateway closed, buttons work again after the next connection", "err", err, "pause", pause)
		select {
		case <-time.After(pause):
		case <-ctx.Done():
		}
		pause = min(pause*2, maxPause)
	}
}

func (d *discord) session(ctx context.Context, handle func(interaction)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	dial, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	var gateway struct {
		URL string `json:"url"`
	}
	if err := d.do(dial, http.MethodGet, "/gateway", nil, &gateway); err != nil {
		return err
	}
	ws, _, err := websocket.Dial(dial, strings.TrimSuffix(gateway.URL, "/")+"/?v=10&encoding=json", nil)
	if err != nil {
		return err
	}
	defer ws.CloseNow()
	ws.SetReadLimit(4 << 20)
	var hello struct {
		Interval int `json:"heartbeat_interval"`
	}
	var f frame
	if err := wsjson.Read(dial, ws, &f); err != nil {
		return err
	}
	if err := json.Unmarshal(f.Data, &hello); err != nil || f.Op != opHello || hello.Interval < 1000 {
		return errors.New("no proper hello")
	}
	identify := map[string]any{"op": opIdentify, "d": map[string]any{"token": d.token, "intents": 0,
		"properties": map[string]string{"os": "linux", "browser": "horizon", "device": "horizon"}}}
	if err := wsjson.Write(dial, ws, identify); err != nil {
		return err
	}
	every := time.Duration(hello.Interval) * time.Millisecond
	beats := make(chan *int64, 1)
	go func() {
		tick := time.NewTicker(every)
		defer tick.Stop()
		var seq *int64
		for {
			select {
			case <-ctx.Done():
				return
			case seq = <-beats:
				continue
			case <-tick.C:
			}
			w, done := context.WithTimeout(ctx, 10*time.Second)
			err := wsjson.Write(w, ws, map[string]any{"op": opHeartbeat, "d": seq})
			done()
			if err != nil {
				cancel()
				return
			}
		}
	}()
	for {
		// every heartbeat is answered: silence for longer means a dead connection
		r, done := context.WithTimeout(ctx, every*2+10*time.Second)
		var f frame
		err := wsjson.Read(r, ws, &f)
		done()
		if err != nil {
			return err
		}
		if f.Seq != nil {
			select {
			case <-beats: // only the newest number counts
			default:
			}
			beats <- f.Seq
		}
		switch f.Op {
		case opHeartbeat:
			if err := wsjson.Write(ctx, ws, map[string]any{"op": opHeartbeat, "d": f.Seq}); err != nil {
				return err
			}
		case opReconnect, opInvalid:
			return fmt.Errorf("asked to connect again (op %d)", f.Op)
		case opEvent:
			switch f.Type {
			case "READY":
				slog.Info("gateway connected")
				d.connected.Store(true)
				defer d.connected.Store(false)
			case "INTERACTION_CREATE":
				var i interaction
				if err := json.Unmarshal(f.Data, &i); err != nil {
					slog.Warn("bad interaction", "err", err)
				} else if i.Type == interactionButton {
					go handle(i)
				}
			}
		}
	}
}
