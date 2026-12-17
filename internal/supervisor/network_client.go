package supervisor

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/outback-yak/groundstop/internal/api"
	"github.com/outback-yak/groundstop/internal/store"
)

// ErrStopping means the supervisor is on its way out and no longer takes
// changes; the sandbox's kept state does.
var ErrStopping = errors.New("the sandbox is stopping")

// SetNetwork changes the network policy of the running sandbox and returns
// the policy and counts afterwards. A change the supervisor refuses as
// invalid comes back as an *api.Error with the code bad_request.
func (c *Client) SetNetwork(req api.NetworkRequest) (store.NetStatus, error) {
	var out store.NetStatus
	body, err := json.Marshal(req)
	if err != nil {
		return out, err
	}
	resp, err := c.http.Post("http://supervisor"+routeNetwork, "application/json", bytes.NewReader(body))
	if err != nil {
		return out, classify(err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return out, json.NewDecoder(resp.Body).Decode(&out)
	case http.StatusBadRequest:
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return out, &api.Error{Status: http.StatusBadRequest, Code: api.CodeBadRequest, Message: strings.TrimSpace(string(msg))}
	case http.StatusConflict:
		return out, ErrStopping
	}
	return out, errors.New("supervisor: unexpected answer " + resp.Status)
}
