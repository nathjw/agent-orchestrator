// Package headless streams a sandboxed host Chromium through a private CDP pipe.
package headless

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
)

type reply struct {
	ID        int64           `json:"id"`
	SessionID string          `json:"sessionId"`
	Method    string          `json:"method"`
	Params    json.RawMessage `json:"params"`
	Result    json.RawMessage `json:"result"`
	Error     *struct {
		Message string `json:"message"`
	} `json:"error"`
}

type pipeClient struct {
	writer  io.WriteCloser
	writeMu sync.Mutex
	mu      sync.Mutex
	pending map[int64]chan reply
	seq     atomic.Int64
	done    chan struct{}
	event   func(*pipeClient, reply)
}

func newPipe(reader io.Reader, writer io.WriteCloser, event func(*pipeClient, reply)) *pipeClient {
	c := &pipeClient{writer: writer, pending: map[int64]chan reply{}, done: make(chan struct{}), event: event}
	go c.read(reader)
	return c
}

func (c *pipeClient) read(reader io.Reader) {
	defer close(c.done)
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	scanner.Split(func(data []byte, eof bool) (int, []byte, error) {
		if i := bytes.IndexByte(data, 0); i >= 0 {
			return i + 1, data[:i], nil
		}
		if eof && len(data) > 0 {
			return len(data), data, nil
		}
		return 0, nil, nil
	})
	for scanner.Scan() {
		var message reply
		if json.Unmarshal(scanner.Bytes(), &message) != nil {
			continue
		}
		if message.ID != 0 {
			c.mu.Lock()
			pending := c.pending[message.ID]
			c.mu.Unlock()
			if pending != nil {
				select {
				case pending <- message:
				default:
				}
			}
		} else if c.event != nil {
			c.event(c, message)
		}
	}
}

func (c *pipeClient) send(id int64, session, method string, params any) error {
	message := struct {
		ID      int64  `json:"id"`
		Session string `json:"sessionId,omitempty"`
		Method  string `json:"method"`
		Params  any    `json:"params,omitempty"`
	}{id, session, method, params}
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.writer.Write(append(data, 0))
	return err
}

func (c *pipeClient) call(ctx context.Context, session, method string, params, out any) error {
	id := c.seq.Add(1)
	pending := make(chan reply, 1)
	c.mu.Lock()
	c.pending[id] = pending
	c.mu.Unlock()
	defer func() { c.mu.Lock(); delete(c.pending, id); c.mu.Unlock() }()
	if err := c.send(id, session, method, params); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return errors.New("remote browser disconnected")
	case message := <-pending:
		if message.Error != nil {
			return fmt.Errorf("browser: %s", message.Error.Message)
		}
		if out != nil {
			return json.Unmarshal(message.Result, out)
		}
		return nil
	}
}

// acknowledgements must not wait on the same reader which receives replies.
func (c *pipeClient) acknowledge(session string, params any) {
	_ = c.send(c.seq.Add(1), session, "Page.screencastFrameAck", params)
}
