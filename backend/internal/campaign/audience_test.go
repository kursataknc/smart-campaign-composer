package campaign

import (
	"context"
	"reflect"
	"testing"

	"smartcampaign/internal/clock"
	"smartcampaign/internal/segment"
	"smartcampaign/internal/testdb"
)

// sampleRule: Istanbul, added to cart in 30 days, no order in 30 days.
const sampleRule = `{"and":[{"field":"city","op":"eq","value":"Istanbul"},` +
	`{"exists":{"relation":"cart_events","within_days":30,"where":[{"field":"event_type","op":"eq","value":"added"}]}},` +
	`{"not_exists":{"relation":"orders","within_days":30}}]}`

func mustRule(t *testing.T) segment.Node {
	t.Helper()
	n, err := segment.Parse([]byte(sampleRule))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAudience_PerChannelConsent(t *testing.T) {
	pool := testdb.New(t)
	addUser(t, pool, userSpec{ID: 1, SMS: "granted", Email: "revoked", CartDaysAgo: 3})
	addUser(t, pool, userSpec{ID: 2, SMS: "granted", Email: "granted", CartDaysAgo: 3})
	addUser(t, pool, userSpec{ID: 3, SMS: "revoked", Email: "revoked", CartDaysAgo: 3})
	addUser(t, pool, userSpec{ID: 4, CartDaysAgo: 3})                                                    // no consent rows
	addUser(t, pool, userSpec{ID: 5, SMS: "granted", Email: "granted", CartDaysAgo: 3, OrderDaysAgo: 2}) // bought
	addUser(t, pool, userSpec{ID: 6, SMS: "granted", Email: "granted", CartDaysAgo: 3, City: "Ankara"})

	sms, email, err := audienceIDs(context.Background(), pool, mustRule(t), clock.NewFake(testNow))
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{1, 2}; !reflect.DeepEqual(sms, want) {
		t.Errorf("sms = %v, want %v", sms, want)
	}
	if want := []int64{2}; !reflect.DeepEqual(email, want) {
		t.Errorf("email = %v, want %v", email, want)
	}
	if got, want := counts(sms, email), (Counts{SMS: 2, Email: 1, Total: 2}); got != want {
		t.Errorf("counts = %+v, want %+v (the person on both channels counts once)", got, want)
	}
}

func TestWorstFirstName(t *testing.T) {
	pool := testdb.New(t)
	addUser(t, pool, userSpec{ID: 1, First: "Ali"})
	addUser(t, pool, userSpec{ID: 2, First: "İşıl Çağlayan"}) // 13 runes, more bytes
	addUser(t, pool, userSpec{ID: 3, First: "Abcdefghijklmnopqrstuvwxyz"})
	ctx := context.Background()
	if n, err := worstFirstName(ctx, pool, []int64{1, 2}); err != nil || n != 13 {
		t.Errorf("worst over {1,2} = %d, %v; want 13 (runes, not bytes; user 3 is outside the audience)", n, err)
	}
	if n, err := worstFirstName(ctx, pool, nil); err != nil || n != 0 {
		t.Errorf("worst over nobody = %d, %v; want 0", n, err)
	}
}

func TestRecipients_MatchIDs(t *testing.T) {
	pool := testdb.New(t)
	addUser(t, pool, userSpec{ID: 1, First: "Ayşe", SMS: "granted", Email: "revoked", CartDaysAgo: 3})
	addUser(t, pool, userSpec{ID: 2, First: "Mehmet", SMS: "granted", Email: "granted", CartDaysAgo: 3})
	addUser(t, pool, userSpec{ID: 3, First: "Zeynep", SMS: "revoked", Email: "granted", CartDaysAgo: 3})
	ctx := context.Background()
	clk := clock.NewFake(testNow)
	ids, _, err := audienceIDs(ctx, pool, mustRule(t), clk)
	if err != nil {
		t.Fatal(err)
	}
	rs, err := recipients(ctx, pool, mustRule(t), segment.ChannelSMS, clk)
	if err != nil {
		t.Fatal(err)
	}
	want := []recipient{{1, "Ayşe"}, {2, "Mehmet"}}
	if !reflect.DeepEqual(rs, want) || len(ids) != len(want) {
		t.Errorf("recipients = %v (ids %v), want %v", rs, ids, want)
	}
}
