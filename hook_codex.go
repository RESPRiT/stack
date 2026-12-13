package main

import (
	"encoding/json"
	"io"

	"stack/internal/mux"
	"stack/internal/session"
	"stack/internal/store"
)

// A Codex app server may handle several threads. Read the identity from
// the event itself. Do not persist hook payloads, which can contain paths.
func codexHook(command string, input io.Reader) error {
	var event struct {
		Event     string `json:"hook_event_name"`
		SessionID string `json:"session_id"`
		Source    string `json:"source"`
	}
	raw, err := io.ReadAll(input)
	if err != nil || json.Unmarshal(raw, &event) != nil || !session.ValidThreadID(event.SessionID) {
		return nil
	}
	switch {
	case command == "codex-start" && event.Event == "SessionStart":
		if event.Source != "startup" && event.Source != "resume" {
			return nil
		}
		if b := mux.Current(); b == nil || b.Pane() == "" {
			return nil
		}
		dir, err := session.Dir(event.SessionID)
		if err != nil {
			return err
		}
		s, err := store.Load(dir)
		if err != nil || s.TotalDepth() == 0 {
			return err
		}
		// EnsureRunning leaves existing panels alone, even on resume.
		_, err = mux.EnsureRunning(event.SessionID)
		return err
	case command == "codex-end" && event.Event == "SessionEnd":
		_, err := closeSessionPanels(event.SessionID)
		return err
	}
	return nil
}
