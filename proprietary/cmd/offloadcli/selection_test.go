// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package offloadcli

import (
	"reflect"
	"testing"

	"github.com/rocketbyte/offload-runtime/proprietary/pkg/manifest"
	"github.com/rocketbyte/offload-runtime/proprietary/pkg/stack"
)

func TestWithNames(t *testing.T) {
	m, err := manifest.Parse([]byte("version: 1\nservices:\n  dev:\n    image: node:22\n    processes:\n      api: a\n      web: w\n  db:\n    image: postgres:17\n"))
	if err != nil {
		t.Fatal(err)
	}
	all := stack.Selection{}
	stopped := withNames(m, all, []string{"web"}, false)
	if !reflect.DeepEqual(stopped.Only, []string{"api", "db"}) {
		t.Errorf("stop web: %v", stopped.Only)
	}
	if again := withNames(m, stopped, []string{"web"}, true); again.Only != nil {
		t.Errorf("start web again should mean everything: %v", again.Only)
	}
	if none := withNames(m, stack.Selection{Only: []string{"db"}}, []string{"db"}, false); none.Only == nil || len(none.Only) != 0 {
		t.Errorf("stopping the last one should leave nothing: %#v", none.Only)
	}
	if sandbox := withNames(m, stack.Selection{Only: []string{}}, []string{"dev"}, true); !reflect.DeepEqual(sandbox.Only, []string{"api", "web"}) {
		t.Errorf("a sandbox stands for its processes: %v", sandbox.Only)
	}
}

func TestParseStatus(t *testing.T) {
	output := `@@ compose
{"Service":"dev","State":"running","Health":""}
{"Service":"db","State":"running","Health":"starting"}
{"Service":"cache","State":"exited","Health":""}
@@ failed cache
ERR_PNPM_FETCH_401 Unauthorized
@@ processes dev
[{"name":"api","status":"Running","is_running":true},{"name":"web","status":"Disabled","is_running":false},{"name":"job","status":"Pending","is_running":false}]
`
	services, processes, problems := parseStatus(output)
	if problems["cache"] != "ERR_PNPM_FETCH_401 Unauthorized" {
		t.Errorf("problems %v", problems)
	}
	if want := map[string]string{"dev": "running", "db": "starting", "cache": "exited"}; !reflect.DeepEqual(services, want) {
		t.Errorf("services %v", services)
	}
	if want := map[string]string{"api": "running", "web": "stopped", "job": "starting"}; !reflect.DeepEqual(processes, want) {
		t.Errorf("processes %v", processes)
	}
	// Older Compose versions print an array.
	services, _, _ = parseStatus("@@ compose\n" + `[{"Service":"dev","State":"running"}]` + "\n")
	if services["dev"] != "running" {
		t.Errorf("array output: %v", services)
	}
}
