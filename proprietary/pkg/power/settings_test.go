// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package power

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSettingsValidation(t *testing.T) {
	schedule := &Schedule{Days: []string{"mon"}, Time: "08:00"}
	for name, test := range map[string]struct {
		settings Settings
		problem  string
	}{
		"complete":             {Settings{On: "wake", Off: "sleep", AutoOn: true, AutoOff: true, Schedule: schedule}, ""},
		"auto on without on":   {Settings{Off: "sleep", AutoOn: true}, "turns the server on"},
		"auto off without off": {Settings{On: "wake", AutoOff: true}, "turns the server off"},
		"schedule without on":  {Settings{Schedule: schedule}, "turns the server on"},
		"several lines":        {Settings{On: "wake\nrm -rf x"}, "single line"},
		"wait too long":        {Settings{On: "wake", WaitSeconds: 3600}, "between"},
		"invalid time":         {Settings{On: "wake", Schedule: &Schedule{Days: []string{"mon"}, Time: "8:00"}}, "isn't a time"},
		"no days":              {Settings{On: "wake", Schedule: &Schedule{Time: "08:00"}}, "at least one day"},
	} {
		err := test.settings.Validate()
		if (err == nil) != (test.problem == "") || (err != nil && !strings.Contains(err.Error(), test.problem)) {
			t.Errorf("%s: got %v, expected %q", name, err, test.problem)
		}
	}
}

func TestSetKeepsConcurrentChanges(t *testing.T) {
	data := t.TempDir()
	t.Setenv("MUTAGEN_DATA_DIRECTORY", data)
	for _, server := range []string{"local", "", "-oProxyCommand=x", "a b"} {
		if _, err := Set(server, func(*Settings) error { return nil }); err == nil {
			t.Errorf("%q was accepted as a server", server)
		}
	}
	var work sync.WaitGroup
	for _, server := range []string{"a", "b", "user@c"} {
		work.Go(func() {
			if _, err := Set(server, func(s *Settings) error { s.On = "wake " + server; return nil }); err != nil {
				t.Error(err)
			}
		})
	}
	work.Wait()
	servers, err := Load()
	if err != nil || len(servers) != 3 || servers["user@c"].On != "wake user@c" {
		t.Fatalf("got %v, %v", servers, err)
	}
	if info, err := os.Stat(filepath.Join(data, directoryName, settingsName)); err != nil {
		t.Fatal(err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Errorf("settings are readable by others: %v", info.Mode())
	}
	if had, err := Unset("a"); err != nil || !had {
		t.Fatalf("unset: %v, %v", had, err)
	}
	if servers, _ = Load(); len(servers) != 2 {
		t.Errorf("unset left %v", servers)
	}
}

func TestParseSchedule(t *testing.T) {
	for text, expected := range map[string]string{
		"mon-fri 08:00": "mon-fri 08:00",
		"Daily 07:30":   "daily 07:30",
		"sat,sun 10:00": "sun,sat 10:00",
		"fri-mon 09:00": "sun,mon,fri,sat 09:00",
	} {
		if schedule, err := ParseSchedule(text); err != nil || schedule.String() != expected {
			t.Errorf("%q: got %v, %v", text, schedule, err)
		}
	}
	for _, text := range []string{"", "08:00", "mon", "someday 08:00", "mon 24:00", "mon 8:00", "mon 08:00 pm"} {
		if _, err := ParseSchedule(text); err == nil {
			t.Errorf("%q was accepted", text)
		}
	}
}

func TestScheduleDue(t *testing.T) {
	schedule := &Schedule{Days: []string{"mon", "fri"}, Time: "08:00"}
	// January 1, 2027 is a Friday.
	at := func(day, hour, minute int) time.Time { return time.Date(2027, 1, day, hour, minute, 0, 0, time.UTC) }
	for name, test := range map[string]struct {
		last, now time.Time
		due       bool
	}{
		"before":                    {at(1, 7, 59), at(1, 7, 59).Add(30 * time.Second), false},
		"on time":                   {at(1, 7, 59), at(1, 8, 0), true},
		"only once":                 {at(1, 8, 0), at(1, 8, 1), false},
		"another day":               {at(2, 7, 59), at(2, 8, 0), false},
		"slept through it":          {at(1, 2, 0), at(1, 8, 40), true},
		"slept for too long":        {at(1, 2, 0), at(1, 9, 30), false},
		"slept over several days":   {at(1, 9, 0), at(4, 8, 10), true},
		"the clock was turned back": {at(1, 9, 0), at(1, 7, 0), false},
	} {
		if due := schedule.due(test.last, test.now); due != test.due {
			t.Errorf("%s: due is %v", name, due)
		}
	}
	if next := schedule.Next(at(1, 8, 0)); !next.Equal(at(4, 8, 0)) {
		t.Errorf("next is %v", next)
	}
	weekly := &Schedule{Days: []string{"fri"}, Time: "08:00"}
	if next := weekly.Next(at(1, 9, 0)); !next.Equal(at(8, 8, 0)) {
		t.Errorf("next week is %v", next)
	}
}
