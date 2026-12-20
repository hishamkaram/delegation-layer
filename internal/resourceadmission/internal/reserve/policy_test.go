package reserve_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/samplefixture"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/reserve"
)

func TestReserveBytesIsTheSmallerOfOneGiBAndTenPercent(t *testing.T) {
	cases := []struct{ total, want uint64 }{
		{0, 0},
		{4 * samplefixture.GiB, 4 * samplefixture.GiB / 10},
		{10 * samplefixture.GiB, samplefixture.GiB},
		{64 * samplefixture.GiB, samplefixture.GiB},
	}
	for _, tc := range cases {
		if got := reserve.Bytes(tc.total); got != tc.want {
			t.Errorf("reserveBytes(%d) = %d, want %d", tc.total, got, tc.want)
		}
	}
}
