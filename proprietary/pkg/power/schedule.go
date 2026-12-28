// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package power

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	// scheduleInterval is how often the clock is compared with schedules.
	scheduleInterval = 30 * time.Second
	// scheduleGrace is how late a scheduled time still counts, such as
	// after this computer slept through it.
	scheduleGrace = time.Hour
)

// dayNames are the days of the week, indexed by time.Weekday.
var dayNames = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

// Schedule is a time of day on some days of the week, in local time.
type Schedule struct {
	// Days are "mon" to "sun".
	Days []string `json:"days"`
	// Time is "HH:MM", from 00:00 to 23:59.
	Time string `json:"time"`
}

// ParseSchedule reads a schedule such as "mon-fri 08:00", "sat,sun 10:30",
// or "daily 07:00".
func ParseSchedule(text string) (*Schedule, error) {
	fields := strings.Fields(strings.ToLower(text))
	if len(fields) != 2 {
		return nil, fmt.Errorf("%q isn't a schedule; use days and a time, such as \"mon-fri 08:00\" or \"daily 07:30\"", text)
	}
	chosen := make([]bool, len(dayNames))
	for _, part := range strings.Split(fields[0], ",") {
		if part == "daily" {
			part = "sun-sat"
		}
		first, last, isRange := strings.Cut(part, "-")
		if !isRange {
			last = first
		}
		from, to := slices.Index(dayNames, first), slices.Index(dayNames, last)
		if from < 0 || to < 0 {
			return nil, fmt.Errorf("%q isn't a day; use mon, tue, wed, thu, fri, sat, sun, a range such as mon-fri, or daily", part)
		}
		// Ranges can go past the end of the week, such as fri-mon.
		for day := from; ; day = (day + 1) % len(dayNames) {
			chosen[day] = true
			if day == to {
				break
			}
		}
	}
	schedule := &Schedule{Time: fields[1]}
	for day, name := range dayNames {
		if chosen[day] {
			schedule.Days = append(schedule.Days, name)
		}
	}
	return schedule, schedule.validate()
}

func (s *Schedule) validate() error {
	if parsed, err := time.Parse("15:04", s.Time); err != nil || parsed.Format("15:04") != s.Time {
		return fmt.Errorf("%q isn't a time; use 24-hour HH:MM, such as 08:00", s.Time)
	}
	if len(s.Days) == 0 {
		return fmt.Errorf("choose at least one day")
	}
	for _, day := range s.Days {
		if !slices.Contains(dayNames, day) {
			return fmt.Errorf("%q isn't a day", day)
		}
	}
	return nil
}

// String describes the schedule in the form ParseSchedule reads.
func (s *Schedule) String() string {
	days := strings.Join(s.Days, ",")
	switch days {
	case strings.Join(dayNames, ","):
		days = "daily"
	case "mon,tue,wed,thu,fri":
		days = "mon-fri"
	}
	return days + " " + s.Time
}

// Next returns the first scheduled time after a moment, in its time zone.
func (s *Schedule) Next(after time.Time) time.Time {
	at, err := time.Parse("15:04", s.Time)
	if err != nil {
		return time.Time{}
	}
	// A week ahead includes today's weekday again, if its time has passed.
	for offset := 0; offset <= len(dayNames); offset++ {
		next := time.Date(after.Year(), after.Month(), after.Day()+offset, at.Hour(), at.Minute(), 0, 0, after.Location())
		if next.After(after) && slices.Contains(s.Days, dayNames[next.Weekday()]) {
			return next
		}
	}
	return time.Time{}
}

// due reports whether a scheduled time lies between the last time the clock
// was checked and now, and isn't too long ago to still count.
func (s *Schedule) due(last, now time.Time) bool {
	if earliest := now.Add(-scheduleGrace); last.Before(earliest) {
		last = earliest
	}
	next := s.Next(last)
	return !next.IsZero() && !next.After(now)
}

// RunSchedules turns servers on at their scheduled times until ctx ends.
// Failures are recorded, for "eh power status" and the app to show.
func RunSchedules(ctx context.Context, failed func(server string, err error)) {
	// Rounding removes the monotonic clock, which stops while the computer
	// sleeps.
	last := time.Now().Round(0)
	ticker := time.NewTicker(scheduleInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		now := time.Now().Round(0)
		servers, err := Load()
		if err != nil {
			failed("", err)
		}
		for server, entry := range servers {
			if entry.Schedule == nil || !entry.Schedule.due(last, now) {
				continue
			}
			go func() {
				if _, err := (&Controller{}).TurnOn(ctx, server, TriggerSchedule); err != nil {
					failed(server, err)
				}
			}()
		}
		last = now
	}
}
