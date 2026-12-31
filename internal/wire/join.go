package wire

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/boracomet/gockpit/internal/core"
)

// JoinRequest is how a new server introduces itself to its panel.
type JoinRequest struct {
	Token    string `json:"token"`
	Pin      string `json:"pin"`
	Address  string `json:"address"` // "" = where the request comes from
	Port     int    `json:"port"`
	Hostname string `json:"hostname"`
}

type JoinAnswer struct {
	Panel string `json:"panel"` // the fingerprint of the panel's certificate for engines
}

// Join sends the request to a panel whose own certificate has the fingerprint pin.
func Join(ctx context.Context, panel, pin string, in JoinRequest) (a JoinAnswer, err error) {
	body, err := json.Marshal(in)
	if err != nil {
		return a, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+panel+"/join", bytes.NewReader(body))
	if err != nil {
		return a, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	c := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: Pinned(pin, nil)}}
	res, err := c.Do(req)
	if err != nil {
		return a, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return a, err
	}
	if res.StatusCode != http.StatusOK {
		var e struct{ Error *core.Error }
		if json.Unmarshal(raw, &e) == nil && e.Error != nil {
			return a, e.Error
		}
		return a, fmt.Errorf("the panel answered %d", res.StatusCode)
	}
	return a, json.Unmarshal(raw, &a)
}
