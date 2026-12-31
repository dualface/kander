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
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dualface/kander/v2/api"
)

var (
	importTimeout        = 6 * time.Minute
	importStreamIdle     = 2 * time.Minute
	errImportIdle        = errors.New("lost the connection: no line from the server")
	importUploadDeadline = api.ImportUploadDeadline
	importUploadSlack    = time.Minute
	gcTimeout            = 30 * time.Minute

	ErrImportUnsupported = errors.New("the running server does not support online import")
	ErrGCUnsupported     = errors.New("the running server does not support server gc")
	ErrHooksUnsupported  = errors.New("the running server does not support server hooks")
)

const importLineLimit = 1 << 20

func (c *Client) Health(ctx context.Context) (api.Health, error) {
	return doJSON[api.Health](ctx, c, call{method: http.MethodGet, path: "/api/v1/health"})
}

func (c *Client) ServerInfo(ctx context.Context) (api.ServerInfo, error) {
	return doJSON[api.ServerInfo](ctx, c, call{method: http.MethodGet, path: "/api/v1/server"})
}

func (c *Client) RulesStatus(ctx context.Context) (api.RulesStatus, error) {
	return doJSON[api.RulesStatus](ctx, c, call{method: http.MethodGet, path: api.RulesStatusRoute})
}

func (c *Client) noRedirectClient(timeout time.Duration) *http.Client {
	h := *c.http
	if timeout < 0 {
		h.Timeout = 0
	} else if timeout > 0 {
		h.Timeout = timeout
	}
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &h
}

func (c *Client) newDirectRequest(ctx context.Context, method, route string, query url.Values, body io.Reader) (*http.Request, error) {
	u := *c.base
	u.Path += route
	if len(query) > 0 {
		u.RawQuery = query.Encode()
	}
	return http.NewRequestWithContext(ctx, method, u.String(), body)
}

func (c *Client) setBaseHeaders(req *http.Request) {
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(c.requestProtocol()))
	if os.Getenv("KANDER_COORDINATOR_EXECUTION_ID") != "" {
		req.Header.Set(api.HeaderOrchestration, "legacy")
	}
	req.Header.Set(api.HeaderClientID, c.clientID)
}

type unsupportedNonKanderError struct {
	sentinel  error
	nonKander *NonKanderHTTPError
}

func (e *unsupportedNonKanderError) Error() string   { return e.sentinel.Error() }
func (e *unsupportedNonKanderError) Unwrap() []error { return []error{e.sentinel, e.nonKander} }

func decodeAdminError(status int, data []byte, unsupportedErr error) error {
	e := &api.Error{Status: status}
	if json.Unmarshal(data, e) == nil && strings.TrimSpace(e.Code) != "" {
		if (status == http.StatusNotFound && e.Code == api.CodeRouteNotFound) ||
			(status == http.StatusMethodNotAllowed && e.Code == api.CodeMethodNotAllowed) {
			return unsupportedErr
		}
		return e
	}
	e.Code, e.Message = api.CodeInternal, strings.TrimSpace(string(data))
	nonKander := &NonKanderHTTPError{API: e}
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		return &unsupportedNonKanderError{sentinel: unsupportedErr, nonKander: nonKander}
	}
	return nonKander
}

func (c *Client) Shutdown(ctx context.Context, token string) error {
	req, err := c.newDirectRequest(ctx, http.MethodPost, "/api/v1/server/shutdown", nil, nil)
	if err != nil {
		return err
	}
	req.Header.Set(api.HeaderAdminToken, token)
	resp, err := c.noRedirectClient(0).Do(req)
	if err != nil {
		return &TransportError{Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if readErr == nil {
			e := &api.Error{Status: resp.StatusCode}
			if json.Unmarshal(data, e) == nil && strings.TrimSpace(e.Code) != "" {
				return e
			}
		}
		msg := strings.TrimSpace(string(data))
		if msg == "" {
			msg = "server shutdown refused"
		}
		nonKander := &NonKanderHTTPError{API: &api.Error{Code: api.CodeInvalidRequest, Message: msg, Status: resp.StatusCode}}
		if readErr != nil {
			return errors.Join(nonKander, &TransportError{Err: readErr})
		}
		return nonKander
	}
	return nil
}

func (c *Client) Import(ctx context.Context, token string, in api.ImportRequest) (api.ImportResult, error) {
	return c.ImportWithProgress(ctx, token, in, nil)
}

func (c *Client) ImportWithProgress(ctx context.Context, token string, in api.ImportRequest, progress func(api.ImportProgress)) (api.ImportResult, error) {
	var out api.ImportResult
	payload, err := json.Marshal(in)
	if err != nil {
		return out, err
	}
	ctx, watch := newImportWatch(ctx, importTimeout)
	defer watch.stop()
	req, err := c.newDirectRequest(ctx, http.MethodPost, "/api/v1/server/import", nil, bytes.NewReader(payload))
	if err != nil {
		return out, err
	}
	c.setBaseHeaders(req)
	req.Header.Set(api.HeaderAdminToken, token)
	req.Header.Set("Content-Type", "application/json")
	if progress != nil {
		req.Header.Set("Accept", api.ImportStreamType)
	}
	resp, err := c.noRedirectClient(-1).Do(req)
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
		return out, decodeAdminError(resp.StatusCode, data, ErrImportUnsupported)
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return out, fmt.Errorf("server answer is malformed: %w", err)
	}
	return out, nil
}

func (c *Client) UploadImport(ctx context.Context, project string, archive io.ReadCloser, declared <-chan int64, progress func(api.ImportProgress)) (api.ImportResult, error) {
	var out api.ImportResult
	started := time.Now()
	ctx, watch := newImportWatch(ctx, importUploadDeadline(0)+importUploadSlack)
	defer watch.stop()
	go func() {
		select {
		case n := <-declared:
			watch.limit(started, importUploadDeadline(n)+importUploadSlack)
		case <-ctx.Done():
		}
	}()
	body := &importUploadBody{Reader: archive, close: sync.OnceValue(archive.Close)}
	stopClosing := context.AfterFunc(ctx, func() { _ = body.Close() })
	defer stopClosing()
	defer body.Close()
	if !api.ValidProjectName(project) {
		return out, &api.Error{Code: api.CodeInvalidRequest, Message: api.ProjectNameRule}
	}
	route := strings.Replace(api.ImportUploadRoute, "{name}", project, 1)
	req, err := c.newDirectRequest(ctx, http.MethodPost, route, nil, body)
	if err != nil {
		return out, err
	}
	c.setBaseHeaders(req)
	req.Header.Set("Content-Type", api.ImportUploadType)
	req.Header.Set("Accept", api.ImportStreamType)
	req.Header.Set("Expect", "100-continue")
	c.applyEventLoopHeaders(req)
	resp, err := c.noRedirectClient(-1).Do(req)
	if err != nil {
		return out, &TransportError{Err: err}
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, importLineLimit))
		if readErr == nil {
			e := &api.Error{Status: resp.StatusCode}
			if json.Unmarshal(data, e) == nil && strings.TrimSpace(e.Code) != "" {
				return out, ErrImportUnsupported
			}
		}
		nonKander := &NonKanderHTTPError{API: &api.Error{Status: resp.StatusCode, Code: api.CodeInternal, Message: strings.TrimSpace(string(data))}}
		err := &unsupportedNonKanderError{sentinel: ErrImportUnsupported, nonKander: nonKander}
		if readErr != nil {
			return out, errors.Join(err, &TransportError{Err: readErr})
		}
		return out, err
	case http.StatusOK:
		if !importStreamed(resp) {
			return out, &NonKanderHTTPError{API: &api.Error{Code: api.CodeInternal, Status: resp.StatusCode, Message: "unexpected board upload response"}}
		}
		watch.stream()
		out, err := readImportStream(resp.Body, progress, watch.alive)
		return out, watch.failure(ctx, err)
	default:
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, importLineLimit))
		if readErr == nil {
			e := &api.Error{Status: resp.StatusCode}
			if json.Unmarshal(data, e) == nil && strings.TrimSpace(e.Code) != "" {
				return out, e
			}
		}
		msg := strings.TrimSpace(string(data))
		if msg == "" {
			msg = "board upload refused"
		}
		nonKander := &NonKanderHTTPError{API: &api.Error{Code: api.CodeInternal, Status: resp.StatusCode, Message: msg}}
		if readErr != nil {
			return out, errors.Join(nonKander, &TransportError{Err: readErr})
		}
		return out, nonKander
	}
}

type importUploadBody struct {
	io.Reader
	close func() error
}

func (b *importUploadBody) Close() error { return b.close() }

type importWatch struct {
	cancel context.CancelCauseFunc
	mu     sync.Mutex
	timer  *time.Timer
	idle   time.Duration
}

func newImportWatch(ctx context.Context, limit time.Duration) (context.Context, *importWatch) {
	ctx, cancel := context.WithCancelCause(ctx)
	w := &importWatch{cancel: cancel}
	w.timer = time.AfterFunc(limit, func() { cancel(context.DeadlineExceeded) })
	return ctx, w
}

func (w *importWatch) limit(start time.Time, limit time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.idle == 0 {
		w.timer.Reset(time.Until(start.Add(limit)))
	}
}

func (w *importWatch) stream() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.idle = importStreamIdle
	w.timer.Stop()
	w.timer = time.AfterFunc(w.idle, func() { w.cancel(errImportIdle) })
}

func (w *importWatch) alive() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.idle > 0 {
		w.timer.Reset(w.idle)
	}
}

func (w *importWatch) stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.timer.Stop()
	w.cancel(nil)
}

func (w *importWatch) failure(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); errors.Is(cause, errImportIdle) {
		return &TransportError{Err: fmt.Errorf("%w for %s; the server may still complete the import, run the same command again", errImportIdle, importStreamIdle)}
	}
	return err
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

type ServerHookDeliveriesOptions struct {
	Hook     string
	Status   string
	BeforeID int64
	Limit    int
}

func (c *Client) ServerGC(ctx context.Context, token string, in api.ServerGCRequest) (api.ServerGCReport, error) {
	return doServerAdminJSONValue[api.ServerGCReport](ctx, c, http.MethodPost, "/api/v1/server/gc", nil, token, in, gcTimeout, 64<<20, ErrGCUnsupported)
}

func (c *Client) ServerHooks(ctx context.Context, token string) (api.ServerHookList, error) {
	return doServerAdminJSONValue[api.ServerHookList](ctx, c, http.MethodGet, api.ServerHooksRoute, nil, token, nil, 0, 16<<20, ErrHooksUnsupported)
}

func (c *Client) ServerHookDeliveries(ctx context.Context, token string, opts ServerHookDeliveriesOptions) (api.ServerHookDeliveryPage, error) {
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
	return doServerAdminJSONValue[api.ServerHookDeliveryPage](ctx, c, http.MethodGet, api.ServerHookDeliveriesRoute, q, token, nil, 0, 16<<20, ErrHooksUnsupported)
}

func (c *Client) ServerHookRetry(ctx context.Context, token string, in api.ServerHookRetryRequest) (api.ServerHookRetryResult, error) {
	return doServerAdminJSONValue[api.ServerHookRetryResult](ctx, c, http.MethodPost, api.ServerHookRetryRoute, nil, token, in, 0, 16<<20, ErrHooksUnsupported)
}

func (c *Client) ServerHookReload(ctx context.Context, token string) (api.ServerHookReloadResult, error) {
	return doServerAdminJSONValue[api.ServerHookReloadResult](ctx, c, http.MethodPost, api.ServerHookReloadRoute, nil, token, nil, 0, 16<<20, ErrHooksUnsupported)
}

func doServerAdminJSONValue[T any](ctx context.Context, c *Client, method, route string, query url.Values, token string, in any, timeout time.Duration, maxBytes int64, unsupportedErr error) (T, error) {
	var out T
	err := c.doServerAdminJSON(ctx, method, route, query, token, in, &out, timeout, maxBytes, unsupportedErr)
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
	req, err := c.newDirectRequest(ctx, method, route, query, body)
	if err != nil {
		return err
	}
	c.setBaseHeaders(req)
	req.Header.Set(api.HeaderAdminToken, token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.noRedirectClient(timeout).Do(req)
	if err != nil {
		return &TransportError{Err: err}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return &TransportError{Err: err}
	}
	if resp.StatusCode != http.StatusOK {
		return decodeAdminError(resp.StatusCode, data, unsupportedErr)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("server answer is malformed: %w", err)
	}
	return nil
}
