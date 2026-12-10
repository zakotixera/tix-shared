package task

import (
	"testing"
	"time"

	"github.com/zakotixera/tix-shared/domain/catalog"
	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/money"
)

func TestTaskStateTransitionsAndCatalogValidation(t *testing.T) {
	prod := catalog.Product{
		Platform:         "bilishow",
		ExternalID:       "proj_888",
		Kind:             catalog.KindTicketing,
		Title:            "Bilibili Macro Link 2026",
		RealNamePolicy:   catalog.RealNameOnePerTicket,
		RequiresShipping: false,
		MaxPerOrder:      2,
		SKUs: []catalog.SKU{
			{
				ExternalID: "tier_vip",
				Name:       "VIP S-Area",
				Price:      money.MustNew(128000, money.CNY),
			},
		},
	}

	capPrice := money.MustNew(260000, money.CNY)
	spec := TargetSpec{
		Platform:          "bilishow",
		ProductExternalID: "proj_888",
		CandidateSKUs:     []string{"tier_vip"},
		Quantity:          2,
		AccountIDs:        []id.ID{id.MustNew(id.PrefixAccount)},
		BuyerExternalIDs:  []string{"buyer_1", "buyer_2"},
		MaxTotalPrice:     &capPrice,
	}
	if err := spec.ValidateAgainstProduct(prod); err != nil {
		t.Fatalf("expected valid TargetSpec, got %v", err)
	}

	// Missing second real-name buyer must fail validation.
	badSpec := spec
	badSpec.BuyerExternalIDs = []string{"buyer_1"}
	if err := badSpec.ValidateAgainstProduct(prod); !errx.IsCode(err, errx.CodeInvalidArgument) {
		t.Fatalf("expected invalid argument for missing real-name buyer, got %v", err)
	}

	now := time.Now().UTC()
	tsk := Task{
		ID:     id.MustNew(id.PrefixTask),
		State:  StateDraft,
		Target: spec,
	}
	for _, next := range []State{StateScheduled, StatePrewarming, StateArmed, StateRunning, StateChallenged, StateOrderLocked, StateSucceeded} {
		if err := tsk.TransitionTo(next, now); err != nil {
			t.Fatalf("TransitionTo(%s) failed: %v", next, err)
		}
	}
	if !tsk.State.IsTerminal() {
		t.Fatalf("expected StateSucceeded to be terminal")
	}
	if err := tsk.TransitionTo(StateRunning, now); !errx.IsCode(err, errx.CodeConflict) {
		t.Fatalf("expected illegal transition out of terminal state to return CodeConflict, got %v", err)
	}
}
