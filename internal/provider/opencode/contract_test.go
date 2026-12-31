package opencode

import (
	"strings"
	"testing"

	acpprotocol "github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp"
	oclaunch "github.com/hishamkaram/delegation-layer/internal/provider/opencode/launch"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/runcontract"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

// TestPredicateContractDigestsArePinned binds every registered OpenCode
// contract to its exact bytes. Historical run revisions and acp-v1 never
// change; acp-v2 is the current revision of ordinary tasks and
// acp-interactive-v1 that of interactive ones.
func TestPredicateContractDigestsArePinned(t *testing.T) {
	want := map[string]map[string]string{
		oclaunch.ModeReadOnly: {
			"acp-interactive-v1": "790a53268e9adbfd10751fe3428302b4172f4fb35647a18e8703bc0c2c989379",

			"acp-v2": "baa34ff1bf27c2a15152509de747058d8ac00d48b373729c934c19466d84af57",
			"acp-v1": "84091a88654cbbef98c32c623559b98a510f5edc7e7efc7df47373a47a8115ca",
			"5":      "a5908a2a500a4fc4203b6b16d403e3b2f350380645ee38b4fcdd445ea03b1a3f",
			"4":      "b375397104da62801651c8ad3c2c9f20d6144436264b276b47ae94e2287d7c20",
			"3":      "4fce81c253212816c6a775938cd2194ad8cac29bfe69ae77a78ae025b170c518",
			"2":      "b097c597256043d5776a6fdd7ff526b76cfa19ec058b15ac5160aa54fb1d7352",
			"1":      "b81dbba63db7fe7b902a2cbefaeb277cae79378b3823cd68bfd44989188fa7ec",
		},
		oclaunch.ModeWorkspaceWrite: {
			"acp-interactive-v1": "2513ce04dfda71d2815ffe4cf33ca906b5f3f4f42a4ca231487b525af9d90db5",

			"acp-v2": "e06654f08b1808e1cecd621efe0a7dba2e1179895d2253e754e34a14162f9214",
			"acp-v1": "10d0b4534c133b94adebcb4c4403bd25ae5af9da50732cd28d2f30712d1c1059",
			"5":      "da63dc56abdbe64127c204b3e3afddb3f41f7b9ce12d2d6b2a7c397cee41c8be",
			"4":      "1bdc5fea3de999a79475b080da565e5c74807f1e7d1b44e944002036772e58c9",
			"3":      "7b39a6f70ed5dd6d4a2605ebf5ebe7dc81f4cf7a10e7a95cc5d807baa7666ca6",
			"2":      "08226cfd57f8c882b5866813c849fb06bd802c82d94c992b8e540407e606b147",
			"1":      "31d171b320f766d90e14e23cc6eccf6ce63c5135b70c010f75ec389ffb4d986a",
		},
	}
	for mode, digests := range want {
		for _, reference := range []predicateref.PredicateRef{
			acpprotocol.InteractiveReferenceForMode(mode), acpprotocol.ReferenceForMode(mode), acpprotocol.V1ReferenceForMode(mode), runcontract.ReferenceForMode(mode), runcontract.HistoricalCurrentV4ReferenceForMode(mode),
			runcontract.HistoricalCurrentReferenceForMode(mode), runcontract.HistoricalReferenceForMode(mode), runcontract.LegacyReferenceForMode(mode),
		} {
			if reference.Adapter != oclaunch.Provider || reference.Mode != mode || reference.SHA256 != digests[reference.Version] {
				t.Errorf("%s v%s digest=%s want %s", mode, reference.Version, reference.SHA256, digests[reference.Version])
			}
		}
		if contract := acpprotocol.ContractForMode(mode); taskdigest.ComputeSHA256([]byte(contract)) != digests["acp-v2"] || !strings.HasSuffix(contract, "\n") {
			t.Errorf("%s current contract is not the pinned ACP contract", mode)
		}
	}
	if acpprotocol.ReferenceForMode("unknown") != (predicateref.PredicateRef{}) {
		t.Error("unknown mode produced a reference")
	}
}
