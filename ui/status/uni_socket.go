// Copyright (C) 2026 The HachimiAOSP Project
// SPDX-License-Identifier: Apache-2.0

package status

import (
	"bufio"
	"encoding/json"
	"net"
	"strings"
	"sync"
	"time"
)

type uniSocketEvent struct {
	Type            string `json:"type"`
	ID              uint64 `json:"id,omitempty"`
	Description     string `json:"description,omitempty"`
	StartedUnixNano int64  `json:"started_unix_nano,omitempty"`
	Total           int    `json:"total,omitempty"`
	Finished        int    `json:"finished,omitempty"`
}

type uniSocketOutput struct {
	conn      net.Conn
	events    chan uniSocketEvent
	done      chan struct{}
	closeOnce sync.Once

	mu     sync.Mutex
	closed bool
	nextID uint64
	ids    map[*Action]uint64
}

// NewUniSocketOutput returns a StatusOutput streaming running action events
// to a local Unix domain socket when UNI_STATUS_SOCKET is configured.
// Returns nil without error if socketPath is empty or unreachable.
func NewUniSocketOutput(socketPath string) StatusOutput {
	socketPath = strings.TrimSpace(socketPath)
	if socketPath == "" {
		return nil
	}
	conn, err := net.DialTimeout("unix", socketPath, 200*time.Millisecond)
	if err != nil {
		return nil
	}
	out := &uniSocketOutput{
		conn:   conn,
		events: make(chan uniSocketEvent, 512),
		done:   make(chan struct{}),
		ids:    make(map[*Action]uint64),
	}
	go out.writeLoop()
	return out
}

func actionDescription(action *Action) string {
	if action == nil {
		return ""
	}
	if desc := strings.TrimSpace(action.Description); desc != "" {
		return desc
	}
	if len(action.Outputs) > 0 {
		if out := strings.TrimSpace(action.Outputs[0]); out != "" {
			return out
		}
	}
	return strings.TrimSpace(action.Command)
}

func (o *uniSocketOutput) enqueue(ev uniSocketEvent) {
	select {
	case o.events <- ev:
	default:
		// Never block soong_ui if the receiver falls behind.
	}
}

func (o *uniSocketOutput) StartAction(action *Action, counts Counts) {
	if action == nil {
		return
	}
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return
	}
	o.nextID++
	id := o.nextID
	o.ids[action] = id
	o.enqueue(uniSocketEvent{
		Type:            "action_start",
		ID:              id,
		Description:     actionDescription(action),
		StartedUnixNano: time.Now().UnixNano(),
		Total:           counts.TotalActions,
	})
	o.mu.Unlock()
}

func (o *uniSocketOutput) FinishAction(result ActionResult, counts Counts) {
	if result.Action == nil {
		return
	}
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return
	}
	id, ok := o.ids[result.Action]
	if ok {
		delete(o.ids, result.Action)
		o.enqueue(uniSocketEvent{
			Type:     "action_finish",
			ID:       id,
			Total:    counts.TotalActions,
			Finished: counts.FinishedActions,
		})
	}
	o.mu.Unlock()
}

func (o *uniSocketOutput) Message(MsgLevel, string) {}

func (o *uniSocketOutput) Write(p []byte) (int, error) {
	return len(p), nil
}

func (o *uniSocketOutput) Flush() {
	o.closeOnce.Do(func() {
		o.mu.Lock()
		o.closed = true
		close(o.events)
		o.mu.Unlock()

		select {
		case <-o.done:
		case <-time.After(250 * time.Millisecond):
		}
		_ = o.conn.Close()
	})
}

func (o *uniSocketOutput) writeLoop() {
	defer close(o.done)
	writer := bufio.NewWriterSize(o.conn, 8192)
	for ev := range o.events {
		payload, err := json.Marshal(ev)
		if err != nil {
			continue
		}
		payload = append(payload, '\n')
		if _, err := writer.Write(payload); err != nil {
			return
		}
		if len(o.events) == 0 {
			_ = o.conn.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
			if err := writer.Flush(); err != nil {
				return
			}
		}
	}
	_ = o.conn.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
	_ = writer.Flush()
}
