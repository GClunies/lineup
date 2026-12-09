package scheduler

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"net"
	"time"
)

// ErrNotRunning is the error of a call that finds no Scheduler on the socket.
var ErrNotRunning = errors.New("the Scheduler is not running: run `lineup restart`")

// Client calls the Scheduler over its Unix socket.
type Client struct {
	Path string
	// Timeout, when not zero, bounds the dial and then the rest of each call.
	Timeout time.Duration
}

// Do sends req and decodes the op's data into out, unless out is nil. A
// refused op returns its error, as a *RepoAsk or a
// *lifecycle.OverThresholdError when it is one. Do returns ErrNotRunning when
// no Scheduler answers on the socket.
func (c Client) Do(req Request, out any) error {
	conn, err := net.DialTimeout("unix", c.Path, cmp.Or(c.Timeout, 2*time.Second))
	if err != nil {
		return ErrNotRunning
	}
	defer conn.Close()
	if c.Timeout > 0 {
		if err := conn.SetDeadline(time.Now().Add(c.Timeout)); err != nil {
			return err
		}
	}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return err
	}
	var resp Response
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return err
	}
	if !resp.OK {
		if resp.Ask != nil {
			return resp.Ask
		}
		if resp.Over != nil {
			return resp.Over
		}
		return errors.New(resp.Error)
	}
	if out != nil && resp.Data != nil {
		return json.Unmarshal(resp.Data, out)
	}
	return nil
}

// Watch calls f with each new Board until the connection ends or f returns false.
func (c Client) Watch(f func(BoardView) bool) error {
	conn, err := net.DialTimeout("unix", c.Path, 2*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := json.NewEncoder(conn).Encode(Request{Op: "watch"}); err != nil {
		return err
	}
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		var v BoardView
		if err := json.Unmarshal(sc.Bytes(), &v); err != nil {
			return err
		}
		if !f(v) {
			return nil
		}
	}
	return sc.Err()
}
