package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"sort"
	"time"
)

const alertHistoryLimit = 10000

// History belongs to the panel owner. Persist it in the same atomic write as
// the incident and email queue, without adding it to the general operations API.
type operationsFile struct {
	*operationsState
	History []alertHistoryItem `json:"alertHistory"`
}

// Only copy the sanitized fields used by the administrator notification.
// Never store request bodies, recipient addresses or raw SMTP errors here.
type alertHistoryItem struct {
	ID            string     `json:"id"`
	MonitorID     string     `json:"monitorID,omitempty"`
	Category      string     `json:"category"`
	CategoryLabel string     `json:"categoryLabel"`
	Title         string     `json:"title"`
	Detail        string     `json:"detail"`
	Severity      string     `json:"severity"`
	Route         string     `json:"route"`
	CreatedAt     time.Time  `json:"createdAt"`
	Delivery      string     `json:"delivery"`
	EmailedAt     *time.Time `json:"emailedAt,omitempty"`
}

func alertHistoryID(incident string, at time.Time) string {
	sum := sha256.Sum256([]byte(incident + "\x00" + at.UTC().Format(time.RFC3339Nano)))
	return hex.EncodeToString(sum[:16])
}

func newAlertHistoryItem(v operationsAlert, at time.Time, delivery string) alertHistoryItem {
	category := v.categoryID()
	def, ok := lookupAlertCategory(category)
	label := def.Label
	if !ok {
		label = "Administrator alert"
	}
	if category == "test-email" {
		label = "Test email"
	}
	item := alertHistoryItem{
		ID: alertHistoryID(v.ID, at), Category: category, CategoryLabel: label, Title: v.Title,
		Detail: v.Detail, Severity: v.Severity, Route: v.Route, CreatedAt: at, Delivery: delivery,
	}
	// Match reminders to this occurrence only. One-off notifications such
	// as sign-ins don't become "resolved" just because they leave the queue.
	if !v.Event && category != "test-email" {
		item.MonitorID = alertHistoryID(v.ID, v.FirstSeen)
	}
	return item
}

func (s *operationsState) appendHistory(item alertHistoryItem) {
	s.history = append(s.history, item)
	if n := len(s.history); n > alertHistoryLimit {
		s.history = s.history[n-alertHistoryLimit:]
	}
}

func (s operationsSettings) historyDelivery(v operationsAlert) string {
	switch {
	case v.ResolvedAt != nil || v.Acknowledged:
		return "not-sent"
	case !s.EmailEnabled:
		return "disabled"
	case !s.alertEmailEnabled(v):
		return "muted"
	default:
		return "pending"
	}
}

func (s *operationsState) recordAlertOpened(v operationsAlert) {
	s.appendHistory(newAlertHistoryItem(v, v.FirstSeen, s.Settings.historyDelivery(v)))
}

// A missing field indicates a pre-history installation. Existing incident IDs
// and timestamps make this migration stable across reads before the next save.
// An explicitly empty array must stay empty after the owner deletes everything.
func (s *operationsState) importAlertHistory() {
	s.history = make([]alertHistoryItem, 0, len(s.Alerts))
	for _, v := range s.Alerts {
		at := v.FirstSeen
		if at.IsZero() {
			at = v.LastSeen
		}
		item := newAlertHistoryItem(v, at, "not-sent")
		if !v.LastEmail.IsZero() {
			sentAt := v.LastEmail
			item.EmailedAt = &sentAt
			item.Delivery = "sent"
			if v.EmailError != "" {
				item.Delivery = "failed"
			}
		} else if s.Settings.historyDelivery(v) == "pending" {
			item.Delivery = "pending"
		}
		s.history = append(s.history, item)
	}
	sort.SliceStable(s.history, func(i, j int) bool { return s.history[i].CreatedAt.Before(s.history[j].CreatedAt) })
	if n := len(s.history); n > alertHistoryLimit {
		s.history = s.history[n-alertHistoryLimit:]
	}
}

// The first submission completes the pending entry. Subsequent reminders and
// retries are separate records, including attempts made after history deletion.
func (s *operationsState) recordAlertSubmission(v operationsAlert, now time.Time, mailErr error) {
	delivery := "sent"
	if mailErr != nil {
		delivery = "failed"
	}
	key := alertHistoryID(v.ID, v.FirstSeen)
	for i := len(s.history) - 1; i >= 0; i-- {
		if s.history[i].ID == key && s.history[i].Delivery == "pending" {
			item := newAlertHistoryItem(v, v.FirstSeen, delivery)
			item.EmailedAt = &now
			s.history[i] = item
			return
		}
	}
	item := newAlertHistoryItem(v, now, delivery)
	item.EmailedAt = &now
	s.appendHistory(item)
}

func (a *App) recordAlertTest(v operationsAlert, mailErr error) {
	operationsMu.Lock()
	defer operationsMu.Unlock()
	s, err := a.readOperations()
	if err == nil {
		s.recordAlertSubmission(v, time.Now().UTC(), mailErr)
		err = a.saveOperations(s)
	}
	if err != nil {
		log.Print("LiteCP could not save the test alert to history")
	}
}

type alertHistoryRow struct {
	alertHistoryItem
	Condition string `json:"condition,omitempty"`
}

func (s operationsState) alertHistoryView(demo bool) []alertHistoryRow {
	live := make(map[string]*operationsAlert, len(s.Alerts))
	for i := range s.Alerts {
		v := &s.Alerts[i]
		live[alertHistoryID(v.ID, v.FirstSeen)] = v
	}
	items := make([]alertHistoryRow, len(s.history))
	for i, item := range s.history {
		if item.Delivery == "pending" {
			item.Delivery = "not-sent"
			if v := live[item.ID]; v != nil && !demo {
				item.Delivery = s.Settings.historyDelivery(*v)
			}
		}
		var condition string
		if item.MonitorID != "" {
			v := live[item.MonitorID]
			switch {
			case v == nil || v.ResolvedAt != nil:
				condition = "resolved"
			case v.Acknowledged:
				condition = "acknowledged"
			default:
				condition = "active"
			}
			item.MonitorID = ""
		}
		items[len(items)-1-i] = alertHistoryRow{item, condition}
	}
	return items
}

func (a *App) alertHistoryAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if validExternalAPIGrant(r) || a.requestOperator(r) != nil || hostingAccountFromRequest(r) != nil {
		writeError(w, 403, "Only the panel owner can manage alert history.")
		return
	}
	switch r.Method {
	case http.MethodGet:
		operationsMu.Lock()
		s, err := a.readOperations()
		operationsMu.Unlock()
		if err != nil {
			writeError(w, 500, "Could not read alert history.")
			return
		}
		writeJSON(w, 200, map[string]any{"items": s.alertHistoryView(a.system.demo), "limit": alertHistoryLimit})
	case http.MethodDelete:
		var input struct {
			IDs     []string `json:"ids"`
			Confirm bool     `json:"confirm"`
		}
		if decodeJSON(r, &input) != nil || !input.Confirm || len(input.IDs) == 0 || len(input.IDs) > alertHistoryLimit {
			writeError(w, 400, "Select and confirm the alerts to delete.")
			return
		}
		selected := make(map[string]bool, len(input.IDs))
		for _, id := range input.IDs {
			if _, err := hex.DecodeString(id); len(id) != 32 || err != nil || selected[id] {
				writeError(w, 400, "Select each alert once using its history ID.")
				return
			}
			selected[id] = true
		}
		deleted, err := a.deleteAlertHistory(selected)
		if err != nil {
			writeError(w, 500, "Could not update alert history. Refresh and try again.")
			return
		}
		if deleted == 0 {
			writeError(w, 409, "Some alerts are no longer in history. Refresh and select them again.")
			return
		}
		_ = a.store.AddActivity("Administrator alert history updated", fmt.Sprintf("History entries deleted: %d.", deleted), "info")
		writeJSON(w, 200, map[string]int{"deleted": deleted})
	default:
		writeError(w, 405, "Use GET or DELETE.")
	}
}

func (a *App) deleteAlertHistory(selected map[string]bool) (int, error) {
	operationsMu.Lock()
	defer operationsMu.Unlock()
	s, err := a.readOperations()
	if err != nil {
		return 0, err
	}
	kept := make([]alertHistoryItem, 0, len(s.history))
	for _, item := range s.history {
		if !selected[item.ID] {
			kept = append(kept, item)
		}
	}
	if len(s.history)-len(kept) != len(selected) {
		return 0, nil
	}
	s.history = kept
	return len(selected), a.saveOperations(s)
}
