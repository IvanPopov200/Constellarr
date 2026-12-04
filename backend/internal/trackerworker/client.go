package trackerworker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

var ErrNotFound = errors.New("private tracker was not found")

var ErrSettingsRejected = errors.New("tracker rejected these settings; check the site address, credentials and required fields")

type Client struct {
	base string
	key  string
	http *http.Client
	done chan struct{}
	stop context.CancelFunc
}

func (c *Client) HTTPClient() *http.Client { return c.http }

func (c *Client) Torznab(id int) (string, string) {
	return c.base + "/" + strconv.Itoa(id) + "/api", c.key
}

func (c *Client) Do(ctx context.Context, method, path string, body any, dst any) error {
	target, err := url.ParseRequestURI(path)
	if err != nil || target.IsAbs() || target.Host != "" || !strings.HasPrefix(target.Path, "/api/v1/") || strings.Contains(target.Path, "..") {
		return errors.New("invalid private tracker request")
	}
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return errors.New("invalid tracker settings")
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return errors.New("invalid private tracker request")
	}
	req.Header.Set("X-Api-Key", c.key)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("private tracker worker is unavailable or still starting")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return ErrSettingsRejected
	case http.StatusUnauthorized, http.StatusForbidden:
		return errors.New("private tracker worker rejected authentication")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("private tracker worker returned HTTP %d", res.StatusCode)
	}
	if dst == nil {
		return nil
	}
	const limit = 16 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(data) > limit || json.Unmarshal(data, dst) != nil {
		return errors.New("invalid response from private tracker worker")
	}
	return nil
}
