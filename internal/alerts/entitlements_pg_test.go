package alerts

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/google/uuid"
)

func TestConcurrentRuleCap_Postgres(t *testing.T) {
	db := testSchema(t, true)
	managedAlerts(t, true)
	store := NewPostgresStore(db)
	ctx := context.Background()
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers*2)
	// Every competing write uses a separate database transaction, as separate
	// gateway replicas would. Mix ordinary rule creation with built-in seeding.
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := &AlertRuleRecord{ID: uuid.NewString(), TenantID: "free", Name: "Errors", Category: "reliability", Severity: "warning", Metric: "error_rate", Operator: ">", DurationSeconds: 60, Filters: []byte("{}"), Enabled: true}
			err := store.CreateAlertRule(ctx, r)
			var capErr *RuleCapError
			if err != nil && !errors.As(err, &capErr) {
				errs <- err
			}
		}()
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := SeedBuiltinRules(ctx, store, "free")
			if err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	enabled := true
	_, count, err := store.ListAlertRules(ctx, "free", nil, &enabled, 100, 0)
	if err != nil || count != 1 {
		t.Fatalf("enabled=%d err=%v", count, err)
	}
}

func TestConcurrentRuleEnableCap_Postgres(t *testing.T) {
	db := testSchema(t, true)
	managedAlerts(t, true)
	store := NewPostgresStore(db)
	ctx := context.Background()
	var rules []*AlertRuleRecord
	for i := 0; i < 8; i++ {
		r := &AlertRuleRecord{ID: uuid.NewString(), TenantID: "free", Name: "Errors", Category: "reliability", Severity: "warning", Metric: "error_rate", Operator: ">", DurationSeconds: 60, Filters: []byte("{}")}
		if err := store.CreateAlertRule(ctx, r); err != nil {
			t.Fatal(err)
		}
		r.Enabled = true
		rules = append(rules, r)
	}
	var wg sync.WaitGroup
	errs := make(chan error, len(rules))
	for _, r := range rules {
		wg.Add(1)
		go func(r *AlertRuleRecord) { defer wg.Done(); errs <- store.UpdateAlertRule(ctx, r) }(r)
	}
	wg.Wait()
	close(errs)
	successes, refused := 0, 0
	for err := range errs {
		var capErr *RuleCapError
		switch {
		case err == nil:
			successes++
		case errors.As(err, &capErr):
			refused++
		default:
			t.Fatal(err)
		}
	}
	if successes != 1 || refused != len(rules)-1 {
		t.Fatalf("success=%d refused=%d", successes, refused)
	}
	// Editing the one already-enabled rule remains allowed at the cap.
	enabled := true
	rows, _, err := store.ListAlertRules(ctx, "free", nil, &enabled, 100, 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%v err=%v", rows, err)
	}
	rows[0].Description = "Updated description"
	if err := store.UpdateAlertRule(ctx, rows[0]); err != nil {
		t.Fatal(err)
	}
}
