// Copyright (C) 2026 The HachimiAOSP Project
// SPDX-License-Identifier: Apache-2.0

package status

import (
	"bufio"
	"encoding/json"
	"net"
	"path/filepath"
	"testing"
)

func TestUniSocketOutputStreamsActions(t *testing.T) {
	if out := NewUniSocketOutput(""); out != nil {
		t.Fatalf("expected nil StatusOutput for empty socket path")
	}

	sockPath := filepath.Join(t.TempDir(), "status.sock")
	listener, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("net.Listen() error = %v", err)
	}
	defer listener.Close()

	received := make(chan []uniSocketEvent, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			received <- nil
			return
		}
		defer conn.Close()
		var events []uniSocketEvent
		scanner := bufio.NewScanner(conn)
		for scanner.Scan() {
			var ev uniSocketEvent
			if err := json.Unmarshal(scanner.Bytes(), &ev); err == nil {
				events = append(events, ev)
			}
		}
		received <- events
	}()

	out := NewUniSocketOutput(sockPath)
	if out == nil {
		t.Fatal("NewUniSocketOutput() returned nil for live socket")
	}
	st := &Status{}
	st.AddOutput(out)

	tool := st.StartTool()
	tool.SetTotalActions(10)
	act := &Action{Description: "clang++ frameworks/base/foo.cpp"}
	tool.StartAction(act)
	tool.FinishAction(ActionResult{Action: act})
	tool.Finish()
	st.Finish()

	events := <-received
	if len(events) != 2 {
		t.Fatalf("received %d events, want 2: %+v", len(events), events)
	}
	if events[0].Type != "action_start" || events[0].ID == 0 || events[0].Description != act.Description || events[0].StartedUnixNano <= 0 || events[0].Total != 10 {
		t.Fatalf("unexpected start event: %+v", events[0])
	}
	if events[1].Type != "action_finish" || events[1].ID != events[0].ID || events[1].Finished != 1 || events[1].Total != 10 {
		t.Fatalf("unexpected finish event: %+v", events[1])
	}
}
