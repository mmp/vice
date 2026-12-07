// log/log_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package log

import (
	"bufio"
	"encoding/json"
	"os"
	"testing"
)

// Every record in a server's log names the build that wrote it; a client's
// records do not.
func TestLogRevision(t *testing.T) {
	for _, server := range []bool{true, false} {
		l := New(server, "info", t.TempDir())
		l.Info("test record")

		f, err := os.Open(l.LogFile)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()

		n := 0
		for sc := bufio.NewScanner(f); sc.Scan(); n++ {
			var rec map[string]any
			if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
				t.Fatal(err)
			}
			if rev, ok := rec["revision"]; ok != server || (ok && rev != VCSRevision()) {
				t.Errorf("server %v: record %v has revision %v, %v", server, rec["msg"], rev, ok)
			}
		}
		if n == 0 {
			t.Errorf("server %v: no records", server)
		}
	}
}
