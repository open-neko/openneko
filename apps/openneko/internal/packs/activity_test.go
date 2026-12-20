package packs

import "testing"

func testChangeset(overrides ActivityChangeset) ActivityChangeset {
	cs := ActivityChangeset{
		ID:            "cs-1",
		Domain:        "catalog",
		OperationID:   "product_update",
		ExecutionMode: "controlled_automation_eligible",
		Status:        "applied",
		Summary:       "Raise price on low-stock products",
		Scope:         map[string]any{},
		CapSnapshot:   map[string]any{},
		CreatedAt:     "2026-09-13T10:00:00.000Z",
		ReconciledAt:  strPtr("2026-09-13T10:01:00.000Z"),
		Rows: []ActivityRow{{
			EntityRef:   "SKU-1",
			BeforeImage: map[string]any{"price": 100.0},
			AfterImage:  map[string]any{"product": map[string]any{"price": 102.0}},
		}},
	}
	if overrides.ID != "" {
		cs.ID = overrides.ID
	}
	if overrides.Domain != "" {
		cs.Domain = overrides.Domain
	}
	if overrides.OperationID != "" {
		cs.OperationID = overrides.OperationID
	}
	if overrides.ExecutionMode != "" {
		cs.ExecutionMode = overrides.ExecutionMode
	}
	if overrides.Status != "" {
		cs.Status = overrides.Status
	}
	if overrides.Summary != "" {
		cs.Summary = overrides.Summary
	}
	if overrides.BulkUUID != nil {
		cs.BulkUUID = overrides.BulkUUID
	}
	if overrides.InverseOfID != nil {
		cs.InverseOfID = overrides.InverseOfID
	}
	if overrides.Scope != nil {
		cs.Scope = overrides.Scope
	}
	if overrides.CapSnapshot != nil {
		cs.CapSnapshot = overrides.CapSnapshot
	}
	if overrides.CreatedAt != "" {
		cs.CreatedAt = overrides.CreatedAt
	}
	if overrides.ReconciledAt != nil {
		cs.ReconciledAt = overrides.ReconciledAt
	}
	if overrides.Rows != nil {
		cs.Rows = overrides.Rows
	}
	return cs
}

func TestMagentoActivityPresentation(t *testing.T) {
	bundle, err := LoadBundle(repoPath("packs", "magento"))
	if err != nil {
		t.Fatal(err)
	}
	controls := bundle.Controls
	t.Run("replaces a reverted change with one current-state activity row", func(t *testing.T) {
		activity := BuildActivity(controls, []ActivityChangeset{
			testChangeset(ActivityChangeset{
				ID:           "cs-original",
				Summary:      "Acceptance catalog price update",
				Scope:        map[string]any{"activityOrigin": "acceptance_test"},
				CreatedAt:    "2026-09-13T10:00:00.000Z",
				ReconciledAt: strPtr("2026-09-13T10:01:00.000Z"),
			}),
			testChangeset(ActivityChangeset{
				ID:           "cs-undo",
				InverseOfID:  strPtr("cs-original"),
				Summary:      "Undo: Acceptance catalog price update",
				Scope:        map[string]any{"activityOrigin": "acceptance_test"},
				CreatedAt:    "2026-09-13T10:02:00.000Z",
				ReconciledAt: strPtr("2026-09-13T10:03:00.000Z"),
			}),
		}, nil)
		if len(activity) != 1 {
			t.Fatalf("len=%d", len(activity))
		}
		got := activity[0]
		if got.ID != "cs-undo" || got.Title != "Price restored" ||
			got.Description != "Restored the original prices for 1 product." ||
			got.Outcome != "reverted" || got.OutcomeLabel != "Reverted" ||
			got.CurrentState == nil || *got.CurrentState != "No current price change" ||
			!got.IsTest || got.Source != "test" || got.SourceLabel != "Local test" ||
			got.Technical.OriginalRequest != "Acceptance catalog price update" ||
			got.Technical.InverseOfReference == nil || *got.Technical.InverseOfReference != "cs-original" {
			t.Fatalf("got %+v", got)
		}
	})

	t.Run("describes live requested and automatic changes in store language", func(t *testing.T) {
		activity := BuildActivity(controls,
			[]ActivityChangeset{
				testChangeset(ActivityChangeset{
					ID:          "cs-auto",
					Domain:      "inventory",
					OperationID: "source_items_save",
					Summary:     "Restock warehouse bin",
					CapSnapshot: map[string]any{"autoRuleId": "rule-1"},
					Rows: []ActivityRow{
						{EntityRef: "SKU-1", BeforeImage: map[string]any{"quantity": 2.0}, AfterImage: map[string]any{"quantity": 10.0}},
						{EntityRef: "SKU-2", BeforeImage: map[string]any{"quantity": 1.0}, AfterImage: map[string]any{"quantity": 5.0}},
					},
				}),
			},
			[]ActivityHandoff{
				{
					ID:        "handoff-1",
					Kind:      "online_refund",
					EntityRef: "000000101",
					Status:    "ready_for_human",
					Draft:     map[string]any{"amount": 49.0},
					Evidence:  map[string]any{"reason": "Customer return"},
					CreatedAt: "2026-09-13T11:00:00.000Z",
				},
			},
		)
		if len(activity) != 2 {
			t.Fatalf("len=%d", len(activity))
		}
		if activity[0].ID != "handoff-1" || activity[0].Title != "Refund ready in Magento Admin" ||
			activity[0].OutcomeLabel != "Action needed" || activity[0].CurrentState == nil ||
			*activity[0].CurrentState != "OpenNeko did not change Magento" || activity[0].IsTest {
			t.Fatalf("got[0] %+v", activity[0])
		}
		if activity[1].ID != "cs-auto" || activity[1].Title != "Inventory updated" ||
			activity[1].Description != "Updated 2 inventory items." ||
			activity[1].Source != "automatic_rule" || activity[1].SourceLabel != "Automatic rule" ||
			activity[1].IsTest {
			t.Fatalf("got[1] %+v", activity[1])
		}
	})

	t.Run("marks acceptance-tagged rules as hidden test fixtures", func(t *testing.T) {
		if !IsTestRule("Catalog rule", map[string]any{"source": "acceptance_test"}) {
			t.Fatal("expected test rule")
		}
		if !IsTestRule("Local acceptance catalog rule", map[string]any{}) {
			t.Fatal("expected test rule by name")
		}
		if IsTestRule("Low-stock price correction", map[string]any{"source": "admin_plain_language"}) {
			t.Fatal("expected non-test rule")
		}
	})
}

func TestActivityWithoutDeclaredLabels(t *testing.T) {
	activity := BuildActivity(nil, []ActivityChangeset{testChangeset(ActivityChangeset{Domain: "billing", OperationID: "invoice_update"})},
		[]ActivityHandoff{{ID: "h-1", Kind: "refund", Status: "ready_for_human", CreatedAt: "2026-09-13T09:00:00.000Z"}})
	if len(activity) != 2 || activity[0].Title != "billing updated" || activity[0].Description != "Completed 1 change." ||
		activity[1].Title != "the connected system task ready for review" {
		t.Fatalf("got %+v", activity)
	}
}

func TestFailedActivityNamesTheDeclaredSystem(t *testing.T) {
	failed := testChangeset(ActivityChangeset{Domain: "billing", OperationID: "invoice_update", Status: "failed"})
	if got := BuildActivity(nil, []ActivityChangeset{failed}, nil); len(got) != 1 || got[0].CurrentState == nil ||
		*got[0].CurrentState != "Current data in the connected system was not confirmed" {
		t.Fatalf("got %+v", got)
	}
	if got := BuildActivity(&Controls{Activity: &ActivityLabels{App: "Ledger"}}, []ActivityChangeset{failed}, nil); *got[0].CurrentState != "Current data in Ledger was not confirmed" {
		t.Fatalf("got %+v", got)
	}
}
