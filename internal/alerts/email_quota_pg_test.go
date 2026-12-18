package alerts

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/google/uuid"
	"github.com/sirupsen/logrus"
)

func TestEmailDailyCap_Postgres(t *testing.T) {
	store := NewPostgresStore(testSchema(t, true))
	ctx := context.Background()
	// Both timestamps fall on the same local day and on different UTC days.
	west := time.FixedZone("UTC-7", -7*60*60)
	before := time.Date(2026, 12, 5, 16, 59, 59, 0, west)
	after := before.Add(time.Second)
	for _, count := range []int{499, 1} {
		if err := store.reserveEmailAt(ctx, "A", "", "", count, false, &before); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.reserveEmailAt(ctx, "A", "", "", 1, false, &before); !errors.Is(err, errDailyEmailLimit) {
		t.Fatalf("501st recipient: got %v", err)
	}
	if err := store.reserveEmailAt(ctx, "B", "", "", 1, false, &before); err != nil {
		t.Fatalf("another tenant: %v", err)
	}
	if err := store.reserveEmailAt(ctx, "A", "", "", 1, false, &after); err != nil {
		t.Fatalf("after UTC midnight: %v", err)
	}
}

func TestEmailDailyCapConcurrent_Postgres(t *testing.T) {
	db := testSchema(t, true)
	db.SetMaxOpenConns(16)
	replicas := []*PostgresStore{NewPostgresStore(db), NewPostgresStore(db)}
	ctx := context.Background()
	now := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	var wg sync.WaitGroup
	var accepted atomic.Int32
	for i := range 64 {
		wg.Add(1)
		go func(store *PostgresStore) {
			defer wg.Done()
			for range 10 {
				err := store.reserveEmailAt(ctx, "A", "", "", 1, false, &now)
				switch {
				case err == nil:
					accepted.Add(1)
				case !errors.Is(err, errDailyEmailLimit):
					t.Errorf("unexpected reservation error: %v", err)
				}
			}
		}(replicas[i%len(replicas)])
	}
	wg.Wait()
	var stored int
	if err := db.Get(&stored, "SELECT recipients FROM alert_email_daily_quota WHERE tenant_id = $1", "A"); err != nil {
		t.Fatal(err)
	}
	if got := accepted.Load(); got != 500 || stored != 500 {
		t.Fatalf("accepted %d and stored %d, want 500 each", got, stored)
	}
}

func TestEmailTestCapAcrossReplicas_Postgres(t *testing.T) {
	managedAlerts(t, false)
	db := testSchema(t, true)
	replicas := []*NotificationRouter{
		NewNotificationRouter(NewPostgresStore(db), nil, ""),
		NewNotificationRouter(NewPostgresStore(db), nil, ""),
	}
	mail := &alertMailer{}
	for _, router := range replicas {
		router.SetEmailSender(mail)
	}
	ctx := context.Background()
	target := &NotificationTargetRecord{ID: uuid.NewString(), TenantID: "A", TargetType: "email",
		EmailAddresses: []string{"first@example.test", "", "second@example.test"}}
	for i := range testEmailsPerDay {
		if err := replicas[i%len(replicas)].SendTestNotification(ctx, target); err != nil {
			t.Fatal(err)
		}
	}
	if err := replicas[1].SendTestNotification(ctx, target); !errors.Is(err, ErrTestEmailLimit) {
		t.Fatalf("sixth test send: got %v", err)
	}
	if len(mail.sent) != 10 {
		t.Fatalf("sent to %d recipients, want 10", len(mail.sent))
	}
	var count int
	if err := db.Get(&count, "SELECT recipients FROM alert_email_daily_quota WHERE tenant_id = $1", "A"); err != nil || count != 10 {
		t.Fatalf("recorded %d test recipients, want 10: %v", count, err)
	}
}

func TestEmailTestCapRollingWindowAndDailyRefusal_Postgres(t *testing.T) {
	store := NewPostgresStore(testSchema(t, true))
	ctx := context.Background()
	before := time.Date(2026, 12, 5, 23, 59, 59, 0, time.UTC)
	after := before.Add(time.Second)
	if err := store.reserveEmailAt(ctx, "A", "", "", 500, false, &before); err != nil {
		t.Fatal(err)
	}
	if err := store.reserveEmailAt(ctx, "A", "", "", 1, true, &before); !errors.Is(err, errDailyEmailLimit) {
		t.Fatalf("test must also respect daily cap: got %v", err)
	}
	for range testEmailsPerDay {
		if err := store.reserveEmailAt(ctx, "A", "", "", 1, true, &after); err != nil {
			t.Fatalf("daily refusal consumed a test slot: %v", err)
		}
	}
	justBeforeExpiry := after.Add(24*time.Hour - time.Second)
	if err := store.reserveEmailAt(ctx, "A", "", "", 1, true, &justBeforeExpiry); !errors.Is(err, ErrTestEmailLimit) {
		t.Fatalf("UTC midnight reset the rolling test cap: got %v", err)
	}
	expiry := after.Add(24 * time.Hour)
	if err := store.reserveEmailAt(ctx, "A", "", "", 1, true, &expiry); err != nil {
		t.Fatalf("expired test sends still counted: %v", err)
	}
}

func TestEmailDailyRefusalSkipsTargetOnRetry_Postgres(t *testing.T) {
	managedAlerts(t, false)
	db := testSchema(t, true)
	store := NewPostgresStore(db)
	ctx := context.Background()
	rule := &AlertRuleRecord{TenantID: "A", ID: insertRule(t, db, "A", "metric")}
	target := &NotificationTargetRecord{TenantID: "A", ID: uuid.NewString(), EmailAddresses: []string{"hidden@example.test"}}
	eventID := insertEvent(t, db, "A", rule.ID, "firing", time.Now())
	if err := store.reserveEmail(ctx, "A", "", "", 500, false); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	previous := logrus.StandardLogger().Out
	logger.SetOutput(&logs)
	t.Cleanup(func() { logger.SetOutput(previous) })
	router := NewNotificationRouter(store, nil, "")
	mail := &alertMailer{}
	router.SetEmailSender(mail)
	if err := router.sendEmail(ctx, target, rule, "firing", Details{EventID: eventID}); !errors.Is(err, errDailyEmailLimit) {
		t.Fatalf("first refusal: %v", err)
	}
	// Leave room in the counter to show this is the durable retry skip,
	// rather than a second reservation refused by the same full counter.
	if _, err := db.Exec("DELETE FROM alert_email_daily_quota WHERE tenant_id = $1", "A"); err != nil {
		t.Fatal(err)
	}
	replica := NewNotificationRouter(NewPostgresStore(db), nil, "")
	replica.SetEmailSender(mail)
	if err := replica.sendEmail(ctx, target, rule, "firing", Details{EventID: eventID}); !errors.Is(err, errEmailAlreadyRefused) {
		t.Fatalf("retry on another replica: %v", err)
	}
	if len(mail.sent) != 0 || strings.Count(logs.String(), "daily email limit reached") != 1 ||
		strings.Contains(logs.String(), target.EmailAddresses[0]) ||
		!strings.Contains(logs.String(), "tenant_id=A") || !strings.Contains(logs.String(), "rule_id="+rule.ID) ||
		!strings.Contains(logs.String(), "target_id="+target.ID) {
		t.Fatal("refusal sent mail or did not log one line with only delivery identifiers")
	}
	target.ID = uuid.NewString()
	if err := replica.sendEmail(ctx, target, rule, "firing", Details{EventID: eventID}); err != nil || len(mail.sent) != 1 {
		t.Fatalf("another target was blocked after a refusal: %v", err)
	}
}
