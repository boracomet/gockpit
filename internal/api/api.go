// Package api talks to the panel from the command line and the terminal, over a socket only root can reach.
package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/coder/websocket"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

var Socket = brand.Own + "/panel.sock"

type Client struct {
	http   *http.Client
	Locale string
	As     string     // act as this person, by number or e-mail address. Empty is the first administrator
	Step   func(Task) // hears how far the work is that Watch follows
}

func New(locale string) *Client {
	return &Client{Locale: locale, http: &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", Socket)
	}}}}
}

// Shown is something the person has to read or copy.
type Shown struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Image string `json:"image"`
	File  string `json:"file"`
	Link  string `json:"link"`
}

// Done is the answer to an action.
type Done struct {
	Message string          `json:"message"`
	Go      string          `json:"go"`
	Task    int64           `json:"task"`
	Show    []Shown         `json:"show"`
	Data    json.RawMessage `json:"data"`
}

// With adds such a line.
func (d Done) With(name, value string) Done {
	d.Show = append(d.Show, Shown{Name: name, Value: value})
	return d
}

var ErrAway = &core.Error{Status: 503, Code: "away", Msg: core.Tf("The panel does not answer. Is it running? systemctl status %s", "Panel yanıt vermiyor. Çalışıyor mu? systemctl status %s", brand.Bin)}

func (c *Client) Do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	switch v := in.(type) {
	case nil:
	case []byte: // a picture
		body = bytes.NewReader(v)
	case io.Reader: // a file, as it is
		body = v
	default:
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	res, err := c.Stream(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch to := out.(type) {
	case *json.RawMessage:
		*to, err = io.ReadAll(res.Body)
		return err
	case io.Writer:
		_, err = io.Copy(to, res.Body)
		return err
	}
	if w, ok := out.(io.Writer); ok {
		_, err = io.Copy(w, res.Body)
		return err
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}

// Stream asks for something that is too large to hold at once: a file on its way in or out. The caller closes the body.
func (c *Client) Stream(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://panel"+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Language", c.Locale)
	if c.As != "" {
		req.Header.Set("X-As", c.As)
	}
	res, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return nil, err
		}
		return nil, ErrAway.With(err)
	}
	if res.StatusCode < 300 {
		return res, nil
	}
	defer res.Body.Close()
	return nil, refusal(res)
}

// refusal is why the panel did not do it.
func refusal(res *http.Response) error {
	var e struct {
		Error struct {
			Status  int       `json:"status"`
			Code    string    `json:"code"`
			Field   string    `json:"field"`
			Message core.Text `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(res.Body).Decode(&e); err != nil || e.Error.Code == "" {
		return core.ErrServer
	}
	return &core.Error{Status: e.Error.Status, Code: e.Error.Code, Field: e.Error.Field, Msg: e.Error.Message}
}

// Fetch writes a download to w.
func (c *Client) Fetch(ctx context.Context, path string, w io.Writer) error {
	return c.Do(ctx, http.MethodGet, path, nil, w)
}

// Send uploads a file.
func (c *Client) Send(ctx context.Context, path string, r io.Reader) (d Done, err error) {
	return d, c.Do(ctx, http.MethodPut, path, r, &d)
}

func (c *Client) Get(ctx context.Context, path string, out any) error {
	return c.Do(ctx, http.MethodGet, path, nil, out)
}

func (c *Client) Post(ctx context.Context, path string, in any) (d Done, err error) {
	if in == nil {
		in = struct{}{}
	}
	return d, c.Do(ctx, http.MethodPost, path, in, &d)
}

// Line opens a terminal of the panel, see internal/web/terminal.go.
func (c *Client) Line(ctx context.Context, path string) (*websocket.Conn, error) {
	h := http.Header{"Accept-Language": {c.Locale}}
	if c.As != "" {
		h.Set("X-As", c.As)
	}
	w, res, err := websocket.Dial(ctx, "ws://panel"+path, &websocket.DialOptions{HTTPClient: c.http, HTTPHeader: h})
	if err == nil {
		w.SetReadLimit(1 << 20)
		return w, nil
	}
	if res == nil {
		return nil, ErrAway.With(err)
	}
	return nil, refusal(res)
}

// Put sends a file as it is.
func (c *Client) Put(ctx context.Context, path string, file []byte) (d Done, err error) {
	return d, c.Do(ctx, http.MethodPut, path, file, &d)
}

type Task struct {
	ID    int64      `json:"id"`
	Title core.Text  `json:"title"`
	State string     `json:"state"`
	Log   string     `json:"log"`
	Error *core.Text `json:"error"`
	Done  int64      `json:"done"` // of All, while it runs and when it tells
	All   int64      `json:"all"`
	What  string     `json:"what"`
}

// Watch follows work in the background and hands on what is new in its log.
func (c *Client) Watch(ctx context.Context, id int64, log func(string)) error {
	seen := 0
	for {
		var t Task
		if err := c.Get(ctx, "/tasks/"+strconv.FormatInt(id, 10), &t); err != nil {
			return err
		}
		if len(t.Log) > seen {
			log(t.Log[seen:])
			seen = len(t.Log)
		}
		if c.Step != nil {
			c.Step(t)
		}
		switch t.State {
		case "done":
			return nil
		case "failed":
			msg := core.ErrServer.Msg
			if t.Error != nil {
				msg = *t.Error
			}
			return core.Conflict(msg)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(700 * time.Millisecond):
		}
	}
}

// Wait returns when the panel answers.
func (c *Client) Wait(ctx context.Context, most time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, most)
	defer cancel()
	for {
		conn, err := net.Dial("unix", Socket)
		if err == nil {
			return conn.Close()
		}
		select {
		case <-ctx.Done():
			return ErrAway.With(err)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// Speak passes one message of an AI program on to the panel, in the Model Context Protocol. What comes back is empty when
// the message wants no answer. With look the program may only read.
func (c *Client) Speak(ctx context.Context, msg []byte, look bool) ([]byte, error) {
	var in struct {
		Method string `json:"method"`
		Params struct {
			Name string                     `json:"name"`
			Meta map[string]json.RawMessage `json:"_meta"`
		} `json:"params"`
	}
	_ = json.Unmarshal(msg, &in) // the panel says what is wrong with it
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://panel/mcp", bytes.NewReader(msg))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	var version string
	if json.Unmarshal(in.Params.Meta["io.modelcontextprotocol/protocolVersion"], &version) == nil && version != "" {
		req.Header.Set("MCP-Protocol-Version", version)
		req.Header.Set("Mcp-Method", in.Method)
		req.Header.Set("Mcp-Name", "=?base64?"+base64.StdEncoding.EncodeToString([]byte(in.Params.Name))+"?=")
	}
	if c.As != "" {
		req.Header.Set("X-As", c.As)
	}
	if look {
		req.Header.Set("X-Look", "1")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, ErrAway.With(err)
	}
	defer res.Body.Close()
	return io.ReadAll(res.Body)
}
