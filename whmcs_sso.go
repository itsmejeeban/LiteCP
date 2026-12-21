package main

import (
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
)

func (a *App) whmcsServerInformation(w http.ResponseWriter) {
	// /proc provides real Linux values. Do not reuse demo fallback load numbers.
	var loads []float64
	if content, err := os.ReadFile("/proc/loadavg"); err == nil {
		fields := strings.Fields(string(content))
		if len(fields) >= 3 {
			for _, field := range fields[:3] {
				value, parseErr := strconv.ParseFloat(field, 64)
				if parseErr != nil || value < 0 || math.IsNaN(value) || math.IsInf(value, 0) {
					loads = nil
					break
				}
				loads = append(loads, value)
			}
		}
	}
	a.store.mu.RLock()
	count := len(a.store.cfg.Sites)
	a.store.mu.RUnlock()
	writeJSON(w, 200, map[string]any{"version": version, "websiteCount": count, "loadAverages": loads})
}
