// Package client talks to the manager's agent API (agentapi.BasePath). Its
// Base is shared with the relay's client.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/luanti-hosting/luanti-hosting/agentapi"
)

// APIError is a non-2xx answer from the manager.
type APIError struct {
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("manager answered %d: %s", e.StatusCode, e.Message)
}

// StatusCode returns the HTTP status of an APIError in err's chain, or 0.
func StatusCode(err error) int {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode
	}
	return 0
}

// Base is a JSON client for one of the manager's versioned machine APIs: it
// sends the protocol header, the bearer value and maps error answers.
type Base struct {
	rootURL        string // the manager, for the unversioned update endpoint
	baseURL        string
	http           *http.Client
	auth           string
	protocolHeader string
	protocol       string
}

// NewBase creates a client for the API below basePath of the manager at baseURL.
func NewBase(baseURL, basePath, protocolHeader string, protocolVersion int) *Base {
	return &Base{
		rootURL:        strings.TrimRight(baseURL, "/"),
		baseURL:        strings.TrimRight(baseURL, "/") + basePath,
		http:           &http.Client{Timeout: 30 * time.Second},
		protocolHeader: protocolHeader,
		protocol:       strconv.Itoa(protocolVersion),
	}
}

// SetAuthorization sets the Authorization value sent on authenticated calls.
func (c *Base) SetAuthorization(v string) {
	c.auth = v
}

// ForNetwork returns a copy of the client that connects only over network,
// "tcp4" or "tcp6", and never through a proxy: the manager then sees the
// address this host has in that family. It shares the credentials.
func (c *Base) ForNetwork(network string) *Base {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	tr.DialContext = func(ctx context.Context, _, addr string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, addr)
	}
	cp := *c
	cp.http = &http.Client{Timeout: 15 * time.Second, Transport: tr}
	return &cp
}

// Client is the agent's client.
type Client struct {
	*Base
}

// New creates a client for the manager at baseURL, e.g. https://hosting.example.
func New(baseURL string) *Client {
	return &Client{NewBase(baseURL, agentapi.BasePath, agentapi.ProtocolHeader, agentapi.ProtocolVersion)}
}

// SetCredentials sets the agent id and secret sent on every authenticated call.
func (c *Client) SetCredentials(agentID, secret string) {
	c.SetAuthorization(agentapi.AuthorizationHeader(agentID, secret))
}

func (c *Client) Register(ctx context.Context, req *agentapi.RegisterRequest) (*agentapi.RegisterResponse, error) {
	resp := &agentapi.RegisterResponse{}
	return resp, c.Call(ctx, http.MethodPost, "/register", false, req, resp)
}

func (c *Client) Heartbeat(ctx context.Context, req *agentapi.HeartbeatRequest) (*agentapi.HeartbeatResponse, error) {
	resp := &agentapi.HeartbeatResponse{}
	return resp, c.Call(ctx, http.MethodPost, "/heartbeat", true, req, resp)
}

func (c *Client) DesiredState(ctx context.Context) (*agentapi.DesiredState, error) {
	resp := &agentapi.DesiredState{}
	return resp, c.Call(ctx, http.MethodGet, "/desired-state", true, nil, resp)
}

func (c *Client) Status(ctx context.Context, report *agentapi.StatusReport) error {
	return c.Call(ctx, http.MethodPost, "/status", true, report, nil)
}

// Update asks which version of its image the agent should run. It works for
// agents too old for the manager's protocol.
func (c *Client) Update(ctx context.Context) (*agentapi.UpdateInfo, error) {
	resp := &agentapi.UpdateInfo{}
	return resp, c.CallRoot(ctx, http.MethodGet, agentapi.UpdatePath, true, nil, resp)
}

// Call sends body as JSON to path below the API's base path and decodes the
// answer into out, if both are set. authed calls carry the Authorization value.
func (c *Base) Call(ctx context.Context, method, path string, authed bool, body, out any) error {
	return c.do(ctx, method, c.baseURL+path, authed, body, out)
}

// CallRoot is Call for a path below the manager's root, outside the API's
// base path.
func (c *Base) CallRoot(ctx context.Context, method, path string, authed bool, body, out any) error {
	return c.do(ctx, method, c.rootURL+path, authed, body, out)
}

func (c *Base) do(ctx context.Context, method, url string, authed bool, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return err
	}
	req.Header.Set(c.protocolHeader, c.protocol)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if authed {
		if c.auth == "" {
			return errors.New("no credentials set")
		}
		req.Header.Set("Authorization", c.auth)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		apiErr := &APIError{StatusCode: resp.StatusCode, Message: http.StatusText(resp.StatusCode)}
		er := &agentapi.ErrorResponse{}
		if json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(er) == nil && er.Message != "" {
			apiErr.Message = er.Message
		}
		return apiErr
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if err = json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode %s response: %w", url, err)
	}
	return nil
}
