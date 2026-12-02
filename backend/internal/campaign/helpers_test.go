package campaign

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

var testNow = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

// userSpec describes one hand-built user. Consent is "granted" or "revoked";
// "" means no consent row.
type userSpec struct {
	ID           int64
	First, City  string
	SMS, Email   string
	CartDaysAgo  int // 0 = no cart event; otherwise one 'added' event
	OrderDaysAgo int // 0 = no order
}

func addUser(t *testing.T, pool *pgxpool.Pool, u userSpec) {
	t.Helper()
	ctx := context.Background()
	phone := fmt.Sprintf("+9055%08d", u.ID)
	city := u.City
	if city == "" {
		city = "Istanbul"
	}
	first := u.First
	if first == "" {
		first = fmt.Sprintf("User%d", u.ID)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, first_name, last_name, email, phone, city, language, created_at)
		VALUES ($1,$2,'Test',$3,$4,$5,'tr',$6)`, u.ID, first, fmt.Sprintf("u%d@example.test", u.ID), phone, city, testNow.Add(-400*24*time.Hour)); err != nil {
		t.Fatalf("insert user %d: %v", u.ID, err)
	}
	for ch, st := range map[string]string{"sms": u.SMS, "email": u.Email} {
		if st == "" {
			continue
		}
		if _, err := pool.Exec(ctx, `INSERT INTO channel_consents (user_id, channel, status, updated_at) VALUES ($1,$2::channel,$3::consent_status,$4)`,
			u.ID, ch, st, testNow); err != nil {
			t.Fatalf("insert consent: %v", err)
		}
	}
	if u.CartDaysAgo > 0 {
		if _, err := pool.Exec(ctx, `INSERT INTO cart_events (user_id, product_id, category, event_type, occurred_at)
			VALUES ($1,'p-1','fashion','added',$2)`, u.ID, testNow.Add(-time.Duration(u.CartDaysAgo)*24*time.Hour)); err != nil {
			t.Fatalf("insert cart event: %v", err)
		}
	}
	if u.OrderDaysAgo > 0 {
		if _, err := pool.Exec(ctx, `INSERT INTO orders (user_id, total, placed_at) VALUES ($1, 10, $2)`,
			u.ID, testNow.Add(-time.Duration(u.OrderDaysAgo)*24*time.Hour)); err != nil {
			t.Fatalf("insert order: %v", err)
		}
	}
}
