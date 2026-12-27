package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const maxReply = 8 << 20

type statusError struct {
	Code  int
	Body  string
	After time.Duration // of a 429
}

func (e *statusError) Error() string { return fmt.Sprintf("status %d: %s", e.Code, e.Body) }

func isStatus(err error, code int) bool {
	var e *statusError
	return errors.As(err, &e) && e.Code == code
}

// call sends one JSON request. Errors never carry the address: the one of an interaction holds a token.
func call(ctx context.Context, c *http.Client, method, address, auth string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return errors.New("bad request address")
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if in != nil {
		kind := "application/json"
		if _, ok := in.(patchBody); ok {
			kind = "application/merge-patch+json"
		}
		req.Header.Set("Content-Type", kind)
	}
	req.Header.Set("User-Agent", "DiscordBot (https://github.com/extoor/horizon, "+version+")")
	resp, err := c.Do(req)
	if err != nil {
		var inner interface{ Unwrap() error }
		if errors.As(err, &inner) && inner.Unwrap() != nil {
			err = inner.Unwrap() // url.Error prints the address
		}
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		e := &statusError{Code: resp.StatusCode, Body: strings.TrimSpace(string(b))}
		var limit struct {
			After float64 `json:"retry_after"`
		}
		if e.Code == http.StatusTooManyRequests && json.Unmarshal(b, &limit) == nil {
			e.After = time.Duration(limit.After * float64(time.Second))
		}
		return e
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxReply)).Decode(out)
}
