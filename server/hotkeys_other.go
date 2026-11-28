//go:build !windows

package main

import (
	"encoding/json"
	"net/http"
)

type HotkeyBinding struct {
	Action    string `json:"action"`
	Modifiers string `json:"modifiers"`
	Key       string `json:"key"`
	Enabled   bool   `json:"enabled"`
}

func startHotkeys(dataDir string, onHotkey func(action string)) {}

func stopHotkeys() {}

func (a *API) handleHotkeys(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode([]HotkeyBinding{})
}
