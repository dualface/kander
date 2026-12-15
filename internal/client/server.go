package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
)

func (c *Client) Health(ctx context.Context) (api.Health, error) {
	var out api.Health
	err := c.do(ctx, call{method: http.MethodGet, path: "/api/v1/health"}, &out)
	return out, err
}

func (c *Client) ServerInfo(ctx context.Context) (api.ServerInfo, error) {
	var out api.ServerInfo
	err := c.do(ctx, call{method: http.MethodGet, path: "/api/v1/server"}, &out)
	return out, err
}

func (c *Client) Shutdown(ctx context.Context, token string) error {
	u := *c.base
	u.Path += "/api/v1/server/shutdown"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set(api.HeaderAdminToken, token)
	h := *c.http
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := h.Do(req)
	if err != nil {
		return &TransportError{Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		return &api.Error{Code: api.CodeInvalidRequest, Message: "server shutdown refused", Status: resp.StatusCode}
	}
	return nil
}

var importTimeout = 6 * time.Minute

var ErrImportUnsupported = errors.New("the running server does not support online import")

const importLineLimit = 1 << 20

func (c *Client) Import(ctx context.Context, token string, in api.ImportRequest) (api.ImportResult, error) {
	return c.ImportWithProgress(ctx, token, in, nil)
}

func (c *Client) ImportWithProgress(ctx context.Context, token string, in api.ImportRequest, progress func(api.ImportProgress)) (api.ImportResult, error) {
	var out api.ImportResult
	payload, err := json.Marshal(in)
	if err != nil {
		return out, err
	}
	u := *c.base
	u.Path += "/api/v1/server/import"
	ctx, watch := newImportWatch(ctx, importTimeout)
	defer watch.stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(payload))
	if err != nil {
		return out, err
	}
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(c.requestProtocol()))
	req.Header.Set(api.HeaderClientID, c.clientID)
	req.Header.Set(api.HeaderAdminToken, token)
	req.Header.Set("Content-Type", "application/json")
	if progress != nil {
		req.Header.Set("Accept", api.ImportStreamType)
	}
	h := *c.http
	h.Timeout = 0
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := h.Do(req)
	if err != nil {
		return out, &TransportError{Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK && importStreamed(resp) {
		watch.stream()
		out, err := readImportStream(resp.Body, progress, watch.alive)
		return out, watch.failure(ctx, err)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return out, &TransportError{Err: err}
	}
	if resp.StatusCode != http.StatusOK {
		e := &api.Error{Status: resp.StatusCode}
		if json.Unmarshal(data, e) == nil && e.Code != "" {
			return out, e
		}
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
			return out, ErrImportUnsupported
		}
		e.Code, e.Message = api.CodeInternal, strings.TrimSpace(string(data))
		return out, e
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return out, fmt.Errorf("server answer is malformed: %w", err)
	}
	return out, nil
}

func importStreamed(resp *http.Response) bool {
	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	return err == nil && mediaType == api.ImportStreamType
}

func readImportStream(body io.Reader, progress func(api.ImportProgress), alive func()) (api.ImportResult, error) {
	var out api.ImportResult
	lines := bufio.NewScanner(body)
	lines.Buffer(nil, importLineLimit)
	for lines.Scan() {
		if alive != nil {
			alive()
		}
		var line api.ImportStreamLine
		if err := json.Unmarshal(lines.Bytes(), &line); err != nil {
			return out, fmt.Errorf("server answer is malformed: %w", err)
		}
		switch {
		case line.Progress != nil:
			if progress != nil {
				progress(*line.Progress)
			}
		case line.Result != nil:
			return *line.Result, nil
		case line.Error != nil:
			line.Error.Status = line.Status
			return out, line.Error
		}
	}
	err := lines.Err()
	if err == nil {
		err = io.ErrUnexpectedEOF
	}
	return out, &TransportError{Err: err}
}

var gcTimeout = 30 * time.Minute

var ErrGCUnsupported = errors.New("the running server does not support server gc")

var ErrHooksUnsupported = errors.New("the running server does not support server hooks")

type ServerHookDeliveriesOptions struct {
	Hook     string
	Status   string
	BeforeID int64
	Limit    int
}

func (c *Client) ServerGC(ctx context.Context, token string, in api.ServerGCRequest) (api.ServerGCReport, error) {
	var out api.ServerGCReport
	err := c.doServerAdminJSON(ctx, http.MethodPost, "/api/v1/server/gc", nil, token, in, &out, gcTimeout, 64<<20, ErrGCUnsupported)
	return out, err
}

func (c *Client) ServerHooks(ctx context.Context, token string) (api.ServerHookList, error) {
	var out api.ServerHookList
	err := c.doServerAdminJSON(ctx, http.MethodGet, api.ServerHooksRoute, nil, token, nil, &out, 0, 16<<20, ErrHooksUnsupported)
	return out, err
}

func (c *Client) ServerHookDeliveries(ctx context.Context, token string, opts ServerHookDeliveriesOptions) (api.ServerHookDeliveryPage, error) {
	var out api.ServerHookDeliveryPage
	q := url.Values{}
	if strings.TrimSpace(opts.Hook) != "" {
		q.Set("hook", opts.Hook)
	}
	if strings.TrimSpace(opts.Status) != "" {
		q.Set("status", opts.Status)
	}
	if opts.BeforeID > 0 {
		q.Set("before_id", strconv.FormatInt(opts.BeforeID, 10))
	}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	err := c.doServerAdminJSON(ctx, http.MethodGet, api.ServerHookDeliveriesRoute, q, token, nil, &out, 0, 16<<20, ErrHooksUnsupported)
	return out, err
}

func (c *Client) ServerHookRetry(ctx context.Context, token string, in api.ServerHookRetryRequest) (api.ServerHookRetryResult, error) {
	var out api.ServerHookRetryResult
	err := c.doServerAdminJSON(ctx, http.MethodPost, api.ServerHookRetryRoute, nil, token, in, &out, 0, 16<<20, ErrHooksUnsupported)
	return out, err
}

func (c *Client) ServerHookReload(ctx context.Context, token string) (api.ServerHookReloadResult, error) {
	var out api.ServerHookReloadResult
	err := c.doServerAdminJSON(ctx, http.MethodPost, api.ServerHookReloadRoute, nil, token, nil, &out, 0, 16<<20, ErrHooksUnsupported)
	return out, err
}

func (c *Client) doServerAdminJSON(ctx context.Context, method, route string, query url.Values, token string, in any, out any, timeout time.Duration, maxBytes int64, unsupportedErr error) error {
	var body io.Reader
	if in != nil {
		payload, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(payload)
	}
	u := *c.base
	u.Path += route
	if len(query) > 0 {
		u.RawQuery = query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return err
	}
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(c.requestProtocol()))
	req.Header.Set(api.HeaderClientID, c.clientID)
	req.Header.Set(api.HeaderAdminToken, token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	h := *c.http
	if timeout > 0 {
		h.Timeout = timeout
	}
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := h.Do(req)
	if err != nil {
		return &TransportError{Err: err}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return &TransportError{Err: err}
	}
	if resp.StatusCode != http.StatusOK {
		e := &api.Error{Status: resp.StatusCode}
		if json.Unmarshal(data, e) == nil && e.Code != "" {
			return e
		}
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
			return unsupportedErr
		}
		e.Code, e.Message = api.CodeInternal, strings.TrimSpace(string(data))
		return e
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("server answer is malformed: %w", err)
	}
	return nil
}
