package stack

import (
	"encoding/json"
	"testing"
)

func TestTransferKeepsMachineLabelWithoutRuntime(t *testing.T) {
	source, dest := tasksFixture(t), tasksFixture(t)
	binding, _ := json.Marshal(RuntimeBinding{Machine: "other-laptop", RemoteMachine: true})
	if _, err := source.service.Store.db.Exec("UPDATE agents SET binding=? WHERE id=?", string(binding), source.aID); err != nil {
		t.Fatal(err)
	}

	b, err := source.service.Store.ExportTransfer(ctx, source.operator.Token, TransferExportRequest{Context: source.ref(0), TransferID: opaqueID(), Repository: "example.com/machines"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err = dest.service.Store.ImportTransfer(ctx, dest.operator.Token, TransferImportRequest{Bundle: b, AgentHashes: transferHashes(t, source, 0), Machine: "this-laptop"}); err != nil {
		t.Fatal(err)
	}

	var raw string
	if err = dest.service.Store.db.QueryRow("SELECT binding FROM agents WHERE id=?", source.aID).Scan(&raw); err != nil {
		t.Fatal(err)
	}

	var got RuntimeBinding
	if json.Unmarshal([]byte(raw), &got) != nil || got != (RuntimeBinding{Machine: "other-laptop"}) {
		t.Fatal("transfer lost machine label or retained runtime routing")
	}
}

// TestPortableAgentRowKeepsOnlyTheMachine: an imported binding that is empty or
// not text gets the importing machine; one that is not JSON is refused.
func TestPortableAgentRowKeepsOnlyTheMachine(t *testing.T) {
	columns := []string{"binding", "runtime_id", "runtime_state", "observed_at"}
	for _, binding := range []any{nil, "", json.Number("7"), `{"machine":"other","runtime_id":"x"}`} {
		row := []any{binding, "runtime", "running", "now"}
		if err := portableAgentRow(columns, row, "here"); err != nil {
			t.Fatal(binding, err)
		}

		machine := "here"
		if binding == `{"machine":"other","runtime_id":"x"}` {
			machine = "other"
		}

		if want, _ := json.Marshal(RuntimeBinding{Machine: machine}); row[0] != string(want) || row[1] != nil || row[2] != "unknown" || row[3] != "" {
			t.Fatalf("%v gave %v", binding, row)
		}
	}

	requireCode(t, portableAgentRow(columns, []any{"not json", nil, "", ""}, "here"), "invalid_input")
}
