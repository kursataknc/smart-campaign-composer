package seeddata

import (
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

var testNow = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func testConfig() Config { return Config{Users: 5000, Seed: 42, Now: testNow} }

func TestGenerate_deterministic(t *testing.T) {
	a, b := Generate(testConfig()), Generate(testConfig())
	if !reflect.DeepEqual(a, b) {
		t.Fatal("same config must produce an identical dataset")
	}
	cfg := testConfig()
	cfg.Seed = 43
	if reflect.DeepEqual(a, Generate(cfg)) {
		t.Fatal("different Seed must produce a different dataset")
	}
}

func TestGenerate_nowShiftsTimestamps(t *testing.T) {
	shift := 48 * time.Hour
	a := Generate(testConfig())
	cfg := testConfig()
	cfg.Now = testNow.Add(shift)
	b := Generate(cfg)

	if len(a.Users) != len(b.Users) || len(a.Orders) != len(b.Orders) || len(a.CartEvents) != len(b.CartEvents) {
		t.Fatal("Now must not change the shape of the dataset")
	}
	for i := range a.Users {
		if got := b.Users[i].CreatedAt.Sub(a.Users[i].CreatedAt); got != shift {
			t.Fatalf("user %d CreatedAt shifted by %v, want %v", i, got, shift)
		}
	}
	for i := range a.Orders {
		if got := b.Orders[i].PlacedAt.Sub(a.Orders[i].PlacedAt); got != shift {
			t.Fatalf("order %d PlacedAt shifted by %v, want %v", i, got, shift)
		}
	}
	for i := range a.CartEvents {
		if got := b.CartEvents[i].OccurredAt.Sub(a.CartEvents[i].OccurredAt); got != shift {
			t.Fatalf("cart event %d shifted by %v, want %v", i, got, shift)
		}
	}
	for i := range a.Consents {
		if got := b.Consents[i].UpdatedAt.Sub(a.Consents[i].UpdatedAt); got != shift {
			t.Fatalf("consent %d shifted by %v, want %v", i, got, shift)
		}
	}
}

func TestGenerate_noTimestampInTheFuture(t *testing.T) {
	ds := Generate(testConfig())
	for _, o := range ds.Orders {
		if o.PlacedAt.After(testNow) {
			t.Fatalf("order in the future: %v", o.PlacedAt)
		}
	}
	for _, e := range ds.CartEvents {
		if e.OccurredAt.After(testNow) {
			t.Fatalf("cart event in the future: %v", e.OccurredAt)
		}
	}
}

func TestGenerate_uniqueEmailsAndPhones(t *testing.T) {
	ds := Generate(testConfig())
	if len(ds.Users) != 5000 {
		t.Fatalf("users = %d, want 5000", len(ds.Users))
	}
	emails, phones := map[string]bool{}, map[string]bool{}
	ids := map[int64]bool{}
	for _, u := range ds.Users {
		if ids[u.ID] {
			t.Fatalf("duplicate id %d", u.ID)
		}
		ids[u.ID] = true
		if u.Email == "" || emails[u.Email] {
			t.Fatalf("empty or duplicate email %q", u.Email)
		}
		emails[u.Email] = true
		if !strings.HasSuffix(u.Email, "@example.test") {
			t.Fatalf("email %q must use example.test", u.Email)
		}
		for _, r := range u.Email {
			if r > 127 {
				t.Fatalf("email %q must be ascii", u.Email)
			}
		}
		if u.Phone != nil {
			p := *u.Phone
			if phones[p] {
				t.Fatalf("duplicate phone %q", p)
			}
			phones[p] = true
			if len(p) != 13 || !strings.HasPrefix(p, "+905") {
				t.Fatalf("phone %q must look like +905XXXXXXXXX", p)
			}
		}
	}
}

func TestGenerate_consentInvariants(t *testing.T) {
	ds := Generate(testConfig())
	if len(ds.Consents) != 2*len(ds.Users) {
		t.Fatalf("consents = %d, want %d", len(ds.Consents), 2*len(ds.Users))
	}
	users := map[int64]User{}
	for _, u := range ds.Users {
		users[u.ID] = u
	}
	seen := map[[2]string]bool{}
	var sms, email int
	for _, c := range ds.Consents {
		if c.Channel != "sms" && c.Channel != "email" {
			t.Fatalf("bad channel %q", c.Channel)
		}
		if c.Status != "granted" && c.Status != "revoked" {
			t.Fatalf("bad status %q", c.Status)
		}
		k := [2]string{string(rune(c.UserID)), c.Channel}
		if seen[k] {
			t.Fatalf("duplicate consent for user %d %s", c.UserID, c.Channel)
		}
		seen[k] = true
		u := users[c.UserID]
		if c.Status == "granted" && c.Channel == "sms" {
			sms++
			if u.Phone == nil {
				t.Fatalf("user %d has sms granted but no phone", u.ID)
			}
		}
		if c.Status == "granted" && c.Channel == "email" {
			email++
			if u.Email == "" {
				t.Fatalf("user %d has email granted but no email", u.ID)
			}
		}
	}
	n := float64(len(ds.Users))
	if r := float64(sms) / n; r < 0.66 || r > 0.74 {
		t.Errorf("sms granted ratio = %.3f, want ~0.70", r)
	}
	if r := float64(email) / n; r < 0.81 || r > 0.89 {
		t.Errorf("email granted ratio = %.3f, want ~0.85", r)
	}
	var withPhone int
	for _, u := range ds.Users {
		if u.Phone != nil {
			withPhone++
		}
	}
	if r := float64(withPhone) / n; r < 0.93 || r > 0.97 {
		t.Errorf("phone ratio = %.3f, want ~0.95", r)
	}
}

func TestGenerate_hasLongAndTurkishNames(t *testing.T) {
	ds := Generate(testConfig())
	var long, turkish, sSedilla int
	for _, u := range ds.Users {
		n := utf8.RuneCountInString(u.FirstName)
		if n >= 20 {
			long++
			if n > 30 {
				t.Fatalf("long first name has %d runes, want 20-30", n)
			}
		}
		if strings.ContainsAny(u.FirstName+u.LastName, "şğıİöüçŞĞÖÜÇ") {
			turkish++
		}
		if strings.ContainsRune(u.FirstName+u.LastName, 'ş') {
			sSedilla++
		}
	}
	n := len(ds.Users)
	if long*100 < n {
		t.Errorf("long names = %d of %d, want >= 1%%", long, n)
	}
	if turkish*100 < 30*n {
		t.Errorf("names with Turkish characters = %d of %d, want >= 30%%", turkish, n)
	}
	if sSedilla == 0 {
		t.Error("expected some names containing ş")
	}
}

func TestGenerate_hasUsersWithoutHistory(t *testing.T) {
	ds := Generate(testConfig())
	orders, carts := map[int64]bool{}, map[int64]bool{}
	for _, o := range ds.Orders {
		orders[o.UserID] = true
	}
	for _, e := range ds.CartEvents {
		carts[e.UserID] = true
	}
	var noOrders, neither int
	for _, u := range ds.Users {
		if !orders[u.ID] {
			noOrders++
			if !carts[u.ID] {
				neither++
			}
		}
	}
	if noOrders*100 < 20*len(ds.Users) {
		t.Errorf("users without orders = %d, want >= 20%%", noOrders)
	}
	if neither == 0 {
		t.Error("expected users with no orders and no cart events")
	}
}

func TestGenerate_hasRevokedPerChannel(t *testing.T) {
	ds := Generate(testConfig())
	revoked := map[string]int{}
	for _, c := range ds.Consents {
		if c.Status == "revoked" {
			revoked[c.Channel]++
		}
	}
	if revoked["sms"] == 0 || revoked["email"] == 0 {
		t.Fatalf("revoked per channel = %v, want both > 0", revoked)
	}
}

func TestGenerate_sampleBriefAudience(t *testing.T) {
	ds := Generate(testConfig())
	cutoff := testNow.AddDate(0, 0, -30)
	recentCart, recentOrder, sms := map[int64]bool{}, map[int64]bool{}, map[int64]bool{}
	for _, e := range ds.CartEvents {
		if e.EventType == "added" && !e.OccurredAt.Before(cutoff) {
			recentCart[e.UserID] = true
		}
	}
	for _, o := range ds.Orders {
		if !o.PlacedAt.Before(cutoff) {
			recentOrder[o.UserID] = true
		}
	}
	for _, c := range ds.Consents {
		if c.Channel == "sms" && c.Status == "granted" {
			sms[c.UserID] = true
		}
	}
	var n int
	for _, u := range ds.Users {
		if u.City == "Istanbul" && recentCart[u.ID] && !recentOrder[u.ID] && sms[u.ID] {
			n++
		}
	}
	if n < 50 {
		t.Fatalf("sample brief audience = %d, want >= 50", n)
	}
}

func TestGenerate_cityDistribution(t *testing.T) {
	ds := Generate(testConfig())
	counts := map[string]int{}
	for _, u := range ds.Users {
		counts[u.City]++
	}
	n := float64(len(ds.Users))
	for city, want := range map[string]float64{"Istanbul": 0.30, "Ankara": 0.12, "Izmir": 0.10} {
		if r := float64(counts[city]) / n; r < want-0.03 || r > want+0.03 {
			t.Errorf("%s ratio = %.3f, want ~%.2f", city, r, want)
		}
	}
	if len(counts) != 15 {
		t.Errorf("distinct cities = %d, want 15", len(counts))
	}
}
