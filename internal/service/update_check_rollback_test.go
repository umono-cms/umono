package service

import (
	"encoding/json"
	"testing"
)

// TestRecordRolledBackRecordsTheRollback: the state of the update checks
// holds the rolled back update as blocked at the rollback stage.
func TestRecordRolledBackRecordsTheRollback(t *testing.T) {
	svc, _, _ := newUpdateCheckTestService(t, "0.11.2")
	svc.projectDir = t.TempDir()

	writeRolledBackFile(t, svc.projectDir, map[string]any{
		"version": "0.11.3",
		"reason":  "migration",
		"detail":  "v0.11.3/0-a: boom",
	})

	if err := svc.RecordRolledBack(); err != nil {
		t.Fatalf("RecordRolledBack: %v", err)
	}

	state := svc.State()
	if state.Blocked == nil {
		t.Fatal("Blocked is nil, want a blocked update")
	}

	checkBlocked(t, state.Blocked, &UpdateBlocked{
		Version: "0.11.3",
		Stage:   UpdateStageRollback,
		Reason:  "migration",
		Detail:  "v0.11.3/0-a: boom",
	})
}

// TestRecordRolledBackWithoutARecord: the state does not change when no
// update was rolled back.
func TestRecordRolledBackWithoutARecord(t *testing.T) {
	svc, _, _ := newUpdateCheckTestService(t, "0.11.2")
	svc.projectDir = t.TempDir()

	if err := svc.RecordRolledBack(); err != nil {
		t.Fatalf("RecordRolledBack: %v", err)
	}

	state := svc.State()
	if state.Blocked != nil {
		t.Fatalf("Blocked = %+v, want nil", state.Blocked)
	}
}

// TestRecordRolledBackKeepsTheStateOfTheChecks: the record of the rollback
// does not remove the other fields of the state.
func TestRecordRolledBackKeepsTheStateOfTheChecks(t *testing.T) {
	svc, _, _ := newUpdateCheckTestService(t, "0.11.2")
	svc.projectDir = t.TempDir()

	state := svc.State()
	state.Available = "0.11.3"
	state.Target = "0.11.3"
	state.LastSuccessAt = nil

	data, err := json.Marshal(state)
	if err != nil {
		t.Fatalf("marshal the state: %v", err)
	}
	if err := svc.repo.SaveOption(UpdateCheckStateOptionKey, string(data)); err != nil {
		t.Fatalf("save the state: %v", err)
	}

	writeRolledBackFile(t, svc.projectDir, map[string]any{
		"version": "0.11.3",
		"reason":  "startup",
		"detail":  "listen tcp :8999: bind: address already in use",
	})

	if err := svc.RecordRolledBack(); err != nil {
		t.Fatalf("RecordRolledBack: %v", err)
	}

	got := svc.State()
	if got.Available != "0.11.3" {
		t.Errorf("Available = %q, want %q", got.Available, "0.11.3")
	}
	if got.Target != "0.11.3" {
		t.Errorf("Target = %q, want %q", got.Target, "0.11.3")
	}
	if got.Blocked == nil {
		t.Fatal("Blocked is nil, want a blocked update")
	}
}

// TestRecordRolledBackKeepsANewerBlockedUpdate: the stored state holds the
// blocked update when it is a newer release than the record of the
// rollback, and the record replaces a blocked update of an older release.
func TestRecordRolledBackKeepsANewerBlockedUpdate(t *testing.T) {
	svc, _, _ := newUpdateCheckTestService(t, "0.11.2")
	svc.projectDir = t.TempDir()

	state := svc.State()
	state.Blocked = &UpdateBlocked{
		Version: "0.11.4",
		Stage:   UpdateStageCheck,
		Reason:  "theme",
		Detail:  "d",
	}

	data, err := json.Marshal(state)
	if err != nil {
		t.Fatalf("marshal the state: %v", err)
	}
	if err := svc.repo.SaveOption(UpdateCheckStateOptionKey, string(data)); err != nil {
		t.Fatalf("save the state: %v", err)
	}

	writeRolledBackFile(t, svc.projectDir, map[string]any{
		"version": "0.11.3",
		"reason":  "migration",
		"detail":  "v0.11.3/0-a: boom",
	})

	if err := svc.RecordRolledBack(); err != nil {
		t.Fatalf("RecordRolledBack: %v", err)
	}

	got := svc.State()
	checkBlocked(t, got.Blocked, &UpdateBlocked{
		Version: "0.11.4",
		Stage:   UpdateStageCheck,
		Reason:  "theme",
		Detail:  "d",
	})
}

// TestRecordRolledBackReplacesAnOlderBlockedUpdate: the record of the
// rollback replaces a blocked update of an older release.
func TestRecordRolledBackReplacesAnOlderBlockedUpdate(t *testing.T) {
	svc, _, _ := newUpdateCheckTestService(t, "0.11.2")
	svc.projectDir = t.TempDir()

	state := svc.State()
	state.Blocked = &UpdateBlocked{
		Version: "0.11.2",
		Stage:   UpdateStageCheck,
		Reason:  "theme",
		Detail:  "d",
	}

	data, err := json.Marshal(state)
	if err != nil {
		t.Fatalf("marshal the state: %v", err)
	}
	if err := svc.repo.SaveOption(UpdateCheckStateOptionKey, string(data)); err != nil {
		t.Fatalf("save the state: %v", err)
	}

	writeRolledBackFile(t, svc.projectDir, map[string]any{
		"version": "0.11.3",
		"reason":  "migration",
		"detail":  "v0.11.3/0-a: boom",
	})

	if err := svc.RecordRolledBack(); err != nil {
		t.Fatalf("RecordRolledBack: %v", err)
	}

	got := svc.State()
	checkBlocked(t, got.Blocked, &UpdateBlocked{
		Version: "0.11.3",
		Stage:   UpdateStageRollback,
		Reason:  "migration",
		Detail:  "v0.11.3/0-a: boom",
	})
}
