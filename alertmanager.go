package main

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

type alertmanager struct {
	address string
	http    *http.Client
}

type matcher struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Regex bool   `json:"isRegex"`
	Equal bool   `json:"isEqual"`
}

// matchers of a silence: the labels Alertmanager grouped by, else the names of the alerts on the card.
func matchers(c *card) []matcher {
	var out []matcher
	for name, value := range c.Labels {
		if value != "" {
			out = append(out, matcher{Name: name, Value: value, Equal: true})
		}
	}
	if len(out) == 0 {
		var names []string
		for _, a := range c.Alerts {
			if n := regexp.QuoteMeta(a.Labels["alertname"]); n != "" && !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
		out = append(out, matcher{Name: "alertname", Value: strings.Join(names, "|"), Regex: true, Equal: true})
	}
	slices.SortFunc(out, func(a, b matcher) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func (a *alertmanager) mute(ctx context.Context, c *card, from, until time.Time, by string) (string, error) {
	var out struct {
		ID string `json:"silenceID"`
	}
	err := call(ctx, a.http, http.MethodPost, a.address+"/api/v2/silences", "", map[string]any{
		"matchers": matchers(c), "startsAt": from, "endsAt": until, "createdBy": by, "comment": "button in Discord"}, &out)
	return out.ID, err
}

func (a *alertmanager) unmute(ctx context.Context, id string) error {
	err := call(ctx, a.http, http.MethodDelete, a.address+"/api/v2/silence/"+url.PathEscape(id), "", nil, nil)
	if isStatus(err, http.StatusNotFound) {
		return nil
	}
	return err
}

// active returns the fingerprints of all alerts Alertmanager has now, muted ones included.
func (a *alertmanager) active(ctx context.Context) (map[string]bool, error) {
	var list []struct {
		Fingerprint string `json:"fingerprint"`
	}
	if err := call(ctx, a.http, http.MethodGet, a.address+"/api/v2/alerts", "", nil, &list); err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(list))
	for _, x := range list {
		out[x.Fingerprint] = true
	}
	return out, nil
}
