//go:build linux

package procstat

import (
	"strings"
	"testing"
)

func TestParseLinuxProcessScopeStat(t *testing.T) {
	fields := []string{"S", "41", "42", "43"}
	for len(fields) < 19 {
		fields = append(fields, "0")
	}
	fields = append(fields, "12345")
	record, err := Parse([]byte("44 (worker (nested)) " + strings.Join(fields, " ")))
	if err != nil {
		t.Fatal(err)
	}
	if record.Zombie || record.PID != 44 || record.ParentPID != 41 || record.PGID != 42 || record.SessionID != 43 || record.StartToken != "linux:12345" {
		t.Fatalf("parsed Linux process scope = %#v", record)
	}
	fields[19] = "0"
	record, err = Parse([]byte("44 (worker (nested)) " + strings.Join(fields, " ")))
	if err != nil {
		t.Fatalf("parse process from the kernel's first clock tick: %v", err)
	}
	if record.StartToken != "linux:0" {
		t.Fatalf("first-tick start token = %q, want linux:0", record.StartToken)
	}
}

func TestLinuxProcessStatParser(t *testing.T) {
	suffix := append([]string{"S"}, make([]string, 19)...)
	for index := range suffix {
		suffix[index] = "0"
	}
	suffix[0] = "S"
	suffix[19] = "42"
	present, token, err := Live(Identity([]byte("123 (worker (nested)) " + strings.Join(suffix, " "))))
	if err != nil || !present || token != "linux:42" {
		t.Fatalf("parseLinuxProcessStat = (%t, %q, %v)", present, token, err)
	}
	zombieSuffix := append([]string{"Z"}, make([]string, 19)...)
	for index := range zombieSuffix {
		zombieSuffix[index] = "0"
	}
	zombieSuffix[0] = "Z"
	zombieSuffix[19] = "42"
	present, token, err = Live(Identity([]byte("123 (worker) " + strings.Join(zombieSuffix, " "))))
	if err != nil || present || token != "" {
		t.Fatalf("zombie parse = (%t, %q, %v)", present, token, err)
	}
}
