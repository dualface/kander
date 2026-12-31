package client

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/rulespack"
)

func (c *Client) RulesOffer(ctx context.Context, kanderVersion string) (api.RulesOffer, error) {
	q := url.Values{}
	if kanderVersion != "" {
		q.Set("kander_version", kanderVersion)
	}
	return doJSON[api.RulesOffer](ctx, c, call{method: http.MethodGet, path: api.RulesOfferRoute, query: q})
}

func (c *Client) DownloadRulesPackage(ctx context.Context, name string) ([]byte, error) {
	if _, _, ok := rulespack.ParseAssetName(name); !ok {
		return nil, fmt.Errorf("%w: invalid package name %q", rulespack.ErrInvalidPackage, name)
	}
	route := api.RulesPackagesRoute + "/" + url.PathEscape(name)
	req, err := c.newDirectRequest(ctx, http.MethodGet, route, nil, nil)
	if err != nil {
		return nil, err
	}
	c.setBaseHeaders(req)
	req.Header.Set(api.HeaderOperationID, operationID(""))
	resp, err := c.noRedirectClient(0).Do(req)
	if err != nil {
		return nil, &TransportError{Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if readErr != nil {
			return nil, &TransportError{Err: readErr}
		}
		e := &api.Error{Status: resp.StatusCode}
		if json.Unmarshal(data, e) != nil || strings.TrimSpace(e.Code) == "" {
			e.Code, e.Message = api.CodeInternal, strings.TrimSpace(string(data))
			return nil, &NonKanderHTTPError{API: e}
		}
		return nil, e
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, rulespack.MaxArchiveSize+1))
	if err != nil {
		return nil, &TransportError{Err: err}
	}
	if int64(len(data)) > rulespack.MaxArchiveSize {
		return nil, fmt.Errorf("%w: downloaded archive exceeds %d bytes", rulespack.ErrOversized, rulespack.MaxArchiveSize)
	}
	return data, nil
}

func (c *Client) ReportHostRules(ctx context.Context, report api.HostRulesReport) (api.HostRulesRecord, error) {
	return doJSON[api.HostRulesRecord](ctx, c, call{method: http.MethodPost, path: api.HostRulesRoute, body: report})
}

func (c *Client) RulesStatus(ctx context.Context) (api.RulesStatus, error) {
	return doJSON[api.RulesStatus](ctx, c, call{method: http.MethodGet, path: api.RulesStatusRoute})
}
