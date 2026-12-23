// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 Dave O'Connor

package schedule

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// within fails if f takes longer than any schedule should. A rule that spins can't be
// stopped, so without this the whole run would hang.
func within(t interface {
	Helper()
	Fatalf(string, ...any)
}, what string, f func()) {
	t.Helper()
	done := make(chan any, 1)
	go func() {
		defer func() { done <- recover() }()
		f()
	}()
	select {
	case v := <-done:
		if v != nil {
			t.Fatalf("%s: panicked: %v", what, v)
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("%s: still going", what)
	}
}

// use does with a rule what showing a read does.
func use(rule string, start time.Time) error {
	segs := []Segment{New(RRulePacing{RRule: rule, TimeZone: "Europe/Dublin", PerRelease: 1}, 0, 1, start)}
	for _, at := range []time.Time{start, start.AddDate(3, 0, 0)} {
		if _, err := Released(segs, at, weekly(50)); err != nil {
			return err
		}
		if _, _, err := NextRelease(segs, at, weekly(50)); err != nil {
			return err
		}
	}
	return nil
}

// Rules stored before they were refused still have to come back, whatever they say.
func TestHostileStoredRules(t *testing.T) {
	zeros := strings.Repeat("0,", 700) + "0"
	broken := map[string]string{
		"daily spin":       "FREQ=DAILY;INTERVAL=1099511627776",
		"weekly spin":      "FREQ=WEEKLY;INTERVAL=1099511627776",
		"negative":         "FREQ=HOURLY;INTERVAL=-1",
		"memory":           "FREQ=DAILY;BYHOUR=" + zeros + ";BYMINUTE=" + zeros + ";BYSECOND=" + zeros,
		"weekday panic":    "FREQ=MONTHLY;BYDAY=+53MO",
		"easter panic":     "FREQ=YEARLY;BYEASTER=9999",
		"easter underflow": "FREQ=YEARLY;BYEASTER=-300",
	}
	for name, rule := range broken {
		within(t, name, func() {
			if err := use(rule, epoch); !errors.Is(err, ErrInvalidPacing) {
				t.Errorf("%s: %v, want ErrInvalidPacing", name, err)
			}
		})
	}
	// These are sound, and have no occurrences.
	for _, rule := range []string{
		"FREQ=HOURLY;INTERVAL=2;BYHOUR=%d", "FREQ=HOURLY;INTERVAL=24;BYHOUR=%d", "FREQ=HOURLY;BYHOUR=%d;BYSETPOS=300",
	} {
		rule = fmt.Sprintf(rule, (epoch.Hour()+1)%24)
		within(t, rule, func() {
			r, err := compile(RRulePacing{RRule: rule, TimeZone: "UTC", PerRelease: 1}, epoch)
			if err != nil {
				t.Errorf("%s: %v", rule, err)
				return
			}
			if at, ok, err := r.nth(1); ok || err != nil {
				t.Errorf("%s: nth = %s, %v, %v", rule, at, ok, err)
			}
		})
	}
}

// Whatever ValidatePacing accepts has to be usable, whenever the read starts.
func TestAcceptedRulesAreUsable(t *testing.T) {
	parts := map[string][]string{
		"INTERVAL":   {"0", "1", "2", "7", "24", "999", "1000", "1001", "-1"},
		"COUNT":      {"0", "1", "5", "-1"},
		"WKST":       {"MO", "SU"},
		"BYSETPOS":   {"1", "-1", "2", "300", "-366"},
		"BYMONTH":    {"1", "2", "2,6", "12", "13"},
		"BYMONTHDAY": {"1", "29", "30", "31", "-31", "-1"},
		"BYYEARDAY":  {"1", "366", "-366"},
		"BYWEEKNO":   {"1", "53", "-53", "-1"},
		"BYDAY":      {"MO", "MO,SU", "+1MO", "+5FR", "-5FR", "+53MO", "-53SU"},
		"BYHOUR":     {"0", "1", "7,19", "23", "24"},
		"BYMINUTE":   {"0", "0,30", "59"},
		"BYSECOND":   {"0", "1,2"},
		"BYEASTER":   {"0", "-47", "49", "-81", "-80", "257", "258"},
	}
	names := []string{
		"INTERVAL", "COUNT", "WKST", "BYSETPOS", "BYMONTH", "BYMONTHDAY", "BYYEARDAY", "BYWEEKNO", "BYDAY", "BYHOUR",
		"BYMINUTE", "BYSECOND", "BYEASTER",
	}
	rapid.Check(t, func(t *rapid.T) {
		rule := "FREQ=" + rapid.SampledFrom([]string{"HOURLY", "DAILY", "WEEKLY", "MONTHLY", "YEARLY"}).Draw(t, "freq")
		for _, name := range rapid.SliceOfNDistinct(rapid.SampledFrom(names), 0, 4, rapid.ID).Draw(t, "parts") {
			rule += ";" + name + "=" + rapid.SampledFrom(parts[name]).Draw(t, name)
		}
		start := epoch.Add(time.Duration(rapid.IntRange(0, 24*400).Draw(t, "hours")) * time.Hour)
		within(t, rule, func() {
			if err := ValidatePacing(RRulePacing{RRule: rule, TimeZone: "Europe/Dublin", PerRelease: 1}); err != nil {
				return
			}
			if err := use(rule, start); err != nil {
				t.Errorf("%s from %s was accepted, then: %v", rule, start, err)
			}
		})
	})
}
