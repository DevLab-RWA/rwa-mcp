package server

import (
	"context"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/devlab-rwa/rwa-watch/pkg/event"
	"github.com/devlab-rwa/rwa-watch/pkg/store"
	"github.com/google/jsonschema-go/jsonschema"
)

type alertsIn struct {
	Target          string `json:"target,omitempty" jsonschema:"name of the token or contract in the settings of rwa-watch, or its address; all of them by default"`
	Since           string `json:"since,omitempty" jsonschema:"start of the period, such as 2027-01-31 or 2027-01-31T09:00:00Z; seven days ago by default"`
	Until           string `json:"until,omitempty" jsonschema:"end of the period, not included; now by default"`
	MinSeverity     string `json:"minSeverity,omitempty" jsonschema:"info, medium or high; info by default"`
	Limit           int    `json:"limit,omitempty" jsonschema:"largest number of events from 1 to 200, the newest first; 50 by default"`
	IncludeEvidence bool   `json:"includeEvidence,omitempty" jsonschema:"add the chain reads behind every event"`
}

type alertsOut struct {
	Since       string `json:"since"`
	Until       string `json:"until"`
	Total       int    `json:"total" jsonschema:"number of events that match"`
	Returned    int    `json:"returned"`
	Explanation string `json:"explanation"`
	Alerts      *Block `json:"alerts"`
}

type alert struct {
	event.Event
	Withdrawn bool `json:"withdrawn"`
}

const quiet = "An empty list does not prove that nothing happened: rwa-watch reports only while it runs and only what its rules cover."

func (s *Server) addAlerts() {
	alerts := list("Events in the format rwa-watch/event/v0, the newest first; withdrawn means that the chain took the event back")
	add(s, "list_alerts", "List alerts",
		"Lists changes that rwa-watch has stored: rights, code, price, supply, redemptions and other rules. It reads the file of rwa-watch and starts no check. "+quiet,
		map[string]*jsonschema.Schema{"alerts": alerts}, s.alerts)
}

func moment(field, s string, otherwise time.Time) (time.Time, error) {
	if s == "" {
		return otherwise, nil
	}
	for _, layout := range []string{time.RFC3339, time.DateOnly} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return otherwise, failure("bad_time", field+" is not a date.", "Write 2027-01-31 or 2027-01-31T09:00:00Z.")
}

func (s *Server) alerts(_ context.Context, in alertsIn) (out alertsOut, err error) {
	path := s.config.WatchState
	if path == "" {
		return out, failure("not_configured", "This server does not know where rwa-watch keeps its events.", "The owner of this server has to set watchState in the settings.")
	}
	if info, err := os.Stat(path); err != nil || info.IsDir() {
		return out, failure("not_configured", "The file of rwa-watch cannot be opened.", "The owner of this server has to check watchState in the settings and start rwa-watch once.")
	}
	now := time.Now().UTC()
	since, err := moment("since", in.Since, now.AddDate(0, 0, -7))
	if err != nil {
		return out, err
	}
	until, err := moment("until", in.Until, now.Add(time.Minute))
	if err != nil {
		return out, err
	}
	order := []event.Severity{event.Info, event.Medium, event.High}
	least := 0
	if in.MinSeverity != "" {
		if least = slices.Index(order, event.Severity(in.MinSeverity)); least < 0 {
			return out, failure("bad_arguments", "minSeverity is unknown.", "Use info, medium or high.")
		}
	}
	switch {
	case in.Limit == 0:
		in.Limit = 50
	case in.Limit < 1 || in.Limit > 200:
		return out, failure("bad_arguments", "limit is out of range.", "Use a number from 1 to 200.")
	}
	records, err := store.New(path).Events()
	if err != nil {
		return out, failure("store_error", "The file of rwa-watch cannot be read.", "The owner of this server has to check the file named in watchState.")
	}
	found, known := []alert{}, in.Target == ""
	for _, r := range slices.Backward(records) {
		e := r.Event
		if in.Target != "" && in.Target != e.Target && !strings.EqualFold(in.Target, e.Subject.Address) {
			continue
		}
		known = true
		at, err := time.Parse(time.RFC3339, e.ObservedAt)
		if err != nil || at.Before(since) || !at.Before(until) || slices.Index(order, e.Severity) < least {
			continue
		}
		if out.Total++; len(found) < in.Limit {
			found = append(found, alert{e, r.Withdrawn})
		}
	}
	out.Since, out.Until, out.Returned = since.Format(time.RFC3339), until.Format(time.RFC3339), len(found)
	if out.Explanation = quiet; out.Total > out.Returned {
		out.Explanation = "Only the newest events are here. Ask for a shorter period or a larger limit to see the others."
	}
	if !known {
		out.Explanation = "There is no stored event of this target at any time. Check its name in the settings of rwa-watch. " + quiet
	}
	var drop []string
	if !in.IncludeEvidence {
		drop = []string{"evidence"}
	}
	out.Alerts, err = block("chain", found, drop...)
	return out, err
}
