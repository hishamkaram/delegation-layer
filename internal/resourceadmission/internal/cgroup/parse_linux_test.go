package cgroup

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestChain(t *testing.T) {
	if got, complete := Chain("m/a/b/c", "m", 10); !complete || !reflect.DeepEqual(got, []string{"m/a/b/c", "m/a/b", "m/a", "m"}) {
		t.Fatalf("chain = %v %v", got, complete)
	}
	if got, complete := Chain("m", "m", 10); !complete || !reflect.DeepEqual(got, []string{"m"}) {
		t.Fatalf("chain = %v %v", got, complete)
	}
}

func TestChainStopsAtTheLimitWithoutBuildingMore(t *testing.T) {
	deep := "m" + strings.Repeat("/x", 1000)
	for _, tc := range []struct {
		name     string
		limit    int
		complete bool
	}{{"exactly the levels needed", 1001, true}, {"one level short", 1000, false}, {"tiny limit", 3, false}} {
		got, complete := Chain(deep, "m", tc.limit)
		if complete != tc.complete || len(got) > tc.limit {
			t.Errorf("%s: %d levels complete %v, want complete %v within %d", tc.name, len(got), complete, tc.complete, tc.limit)
		}
	}
}

func TestParseLimit(t *testing.T) {
	if got, err := ParseLimit("max\n"); err != nil || got.Set {
		t.Fatalf("max = %+v %v, want unset", got, err)
	}
	if got, err := ParseLimit("1048576\n"); err != nil || got != (Limit{Bytes: 1 << 20, Set: true}) {
		t.Fatalf("number = %+v %v", got, err)
	}
	if _, err := ParseLimit("lots"); !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want malformed", err)
	}
}

func TestKeyedValue(t *testing.T) {
	data := "anon 100\ninactive_file 4096\nactive_file 8192\n"
	if got, err := KeyedValue(data, "inactive_file"); err != nil || got != 4096 {
		t.Fatalf("inactive_file = %d %v", got, err)
	}
	if _, err := KeyedValue(data, "slab"); !errors.Is(err, ErrMalformed) {
		t.Fatalf("missing key err = %v, want malformed", err)
	}
	if _, err := KeyedValue("inactive_file x\n", "inactive_file"); !errors.Is(err, ErrMalformed) {
		t.Fatalf("bad number err = %v, want malformed", err)
	}
}

func TestParseCPUMax(t *testing.T) {
	cases := []struct {
		data string
		cpus float64
		has  bool
		bad  bool
	}{
		{"max 100000\n", 0, false, false},
		{"150000 100000\n", 1.5, true, false},
		{"50000 100000", 0.5, true, false},
		{"max\n", 0, false, true},
		{"100 0\n", 0, false, true},
		{"x 100000\n", 0, false, true},
	}
	for _, tc := range cases {
		cpus, has, err := ParseCPUMax(tc.data)
		if cpus != tc.cpus || has != tc.has || (err != nil) != tc.bad {
			t.Errorf("%q: got %v %v %v", tc.data, cpus, has, err)
		}
	}
}

func TestParseCPUSet(t *testing.T) {
	good := map[string]int{"0\n": 1, "0-3\n": 4, "0-3,8,10-11\n": 7, "5-5": 1}
	for data, want := range good {
		if got, err := ParseCPUSet(data); err != nil || got != want {
			t.Errorf("%q = %d %v, want %d", data, got, err, want)
		}
	}
	for _, data := range []string{"", "\n", "a", "3-1", "1-", "-1", "0,,2"} {
		if _, err := ParseCPUSet(data); !errors.Is(err, ErrMalformed) {
			t.Errorf("%q err = %v, want malformed", data, err)
		}
	}
}

func TestParsePSISomeTotal(t *testing.T) {
	data := "some avg10=0.00 avg60=0.10 avg300=0.00 total=2499628\nfull avg10=0.00 avg60=0.00 avg300=0.00 total=7\n"
	if got, err := ParsePSISomeTotal(data); err != nil || got != 2499628 {
		t.Fatalf("total = %d %v, want the some line", got, err)
	}
	for _, bad := range []string{"", "full avg10=0 total=1\n", "some avg10=0\n", "some total=x\n"} {
		if _, err := ParsePSISomeTotal(bad); !errors.Is(err, ErrMalformed) {
			t.Errorf("%q err = %v, want malformed", bad, err)
		}
	}
}
