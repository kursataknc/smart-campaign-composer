package segment

import (
	"context"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/clock"
	"smartcampaign/internal/seeddata"
	"smartcampaign/internal/store"
	"smartcampaign/internal/testdb"
)

// These tests run compiled SQL on a real Postgres (CLAUDE.md hard rule 3) and
// compare it with expectations computed in Go from the generated dataset, never
// from the SQL under test.

var oracleNow = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func seededDB(t *testing.T) (*pgxpool.Pool, seeddata.Dataset) {
	t.Helper()
	ds := seeddata.Generate(seeddata.Config{Users: 5000, Seed: 42, Now: oracleNow})
	pool := testdb.New(t)
	if err := store.SeedAll(context.Background(), pool, ds); err != nil {
		t.Fatalf("SeedAll: %v", err)
	}
	return pool, ds
}

type idSet map[int64]struct{}

func runIDs(t *testing.T, pool *pgxpool.Pool, c Compiled) idSet {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rows, err := pool.Query(ctx, c.SQL, c.Args...)
	if err != nil {
		t.Fatalf("query failed: %v\nSQL: %s\nargs: %#v", err, c.SQL, c.Args)
	}
	defer rows.Close()
	out := idSet{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out[id] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	return out
}

func diffSets(want, got idSet) (missing, extra []int64) {
	for id := range want {
		if _, ok := got[id]; !ok {
			missing = append(missing, id)
		}
	}
	for id := range got {
		if _, ok := want[id]; !ok {
			extra = append(extra, id)
		}
	}
	sort.Slice(missing, func(i, j int) bool { return missing[i] < missing[j] })
	sort.Slice(extra, func(i, j int) bool { return extra[i] < extra[j] })
	return
}

func assertSameSet(t *testing.T, want, got idSet) {
	t.Helper()
	missing, extra := diffSets(want, got)
	if len(missing) == 0 && len(extra) == 0 {
		return
	}
	first := func(s []int64) []int64 {
		if len(s) > 5 {
			return s[:5]
		}
		return s
	}
	t.Fatalf("result set differs: want %d ids, got %d; missing %d (first %v), extra %d (first %v)",
		len(want), len(got), len(missing), first(missing), len(extra), first(extra))
}

// facts is the independent view of the dataset used by every oracle.
type facts struct {
	ds      seeddata.Dataset
	now     time.Time
	city    map[int64]string
	lang    map[int64]string
	granted map[string]map[int64]bool // channel -> user -> consent granted
}

func newFacts(ds seeddata.Dataset, now time.Time) *facts {
	f := &facts{ds: ds, now: now, city: map[int64]string{}, lang: map[int64]string{},
		granted: map[string]map[int64]bool{"sms": {}, "email": {}}}
	for _, u := range ds.Users {
		f.city[u.ID], f.lang[u.ID] = u.City, u.Language
	}
	for _, c := range ds.Consents {
		f.granted[c.Channel][c.UserID] = c.Status == "granted"
	}
	return f
}

func (f *facts) inWindow(ts time.Time, days int) bool {
	lo := f.now.Add(-time.Duration(days) * 24 * time.Hour)
	return !ts.Before(lo) && !ts.After(f.now)
}

func (f *facts) cartUsers(days int, keep func(seeddata.CartEvent) bool) map[int64]bool {
	m := map[int64]bool{}
	for _, e := range f.ds.CartEvents {
		if f.inWindow(e.OccurredAt, days) && keep(e) {
			m[e.UserID] = true
		}
	}
	return m
}

func (f *facts) orderUsers(days int, keep func(seeddata.Order) bool) map[int64]bool {
	m := map[int64]bool{}
	for _, o := range f.ds.Orders {
		if f.inWindow(o.PlacedAt, days) && keep(o) {
			m[o.UserID] = true
		}
	}
	return m
}

func (f *facts) selectUsers(ch string, pred func(id int64) bool) idSet {
	out := idSet{}
	for _, u := range f.ds.Users {
		if f.granted[ch][u.ID] && pred(u.ID) {
			out[u.ID] = struct{}{}
		}
	}
	return out
}

func TestOracle_sampleBrief(t *testing.T) {
	pool, ds := seededDB(t)
	f := newFacts(ds, oracleNow)
	added := f.cartUsers(30, func(e seeddata.CartEvent) bool { return e.EventType == "added" })
	ordered := f.orderUsers(30, func(seeddata.Order) bool { return true })

	for _, ch := range []Channel{ChannelSMS, ChannelEmail} {
		t.Run(string(ch), func(t *testing.T) {
			want := f.selectUsers(string(ch), func(id int64) bool {
				return f.city[id] == "Istanbul" && added[id] && !ordered[id]
			})
			if len(want) < 50 {
				t.Fatalf("oracle audience is only %d users; the sample brief must select a real audience", len(want))
			}
			got := runIDs(t, pool, compileJSON(t, sampleRule, ch))
			assertSameSet(t, want, got)
		})
	}
}

func TestOracle_orNotAndNumbers(t *testing.T) {
	pool, ds := seededDB(t)
	f := newFacts(ds, oracleNow)
	rule := `{"and":[
	  {"not":{"field":"city","op":"eq","value":"Istanbul"}},
	  {"or":[{"field":"language","op":"eq","value":"en"},{"field":"city","op":"in","value":["Ankara","Izmir"]}]},
	  {"exists":{"relation":"cart_events","within_days":60,"where":[{"field":"category","op":"in","value":["home","toys"]}]}},
	  {"not_exists":{"relation":"orders","within_days":90,"where":[{"field":"total","op":"gte","value":500}]}}]}`
	cart := f.cartUsers(60, func(e seeddata.CartEvent) bool { return e.Category == "home" || e.Category == "toys" })
	bigOrder := f.orderUsers(90, func(o seeddata.Order) bool { return o.Total >= 500 })

	for _, ch := range []Channel{ChannelSMS, ChannelEmail} {
		t.Run(string(ch), func(t *testing.T) {
			want := f.selectUsers(string(ch), func(id int64) bool {
				return f.city[id] != "Istanbul" &&
					(f.lang[id] == "en" || f.city[id] == "Ankara" || f.city[id] == "Izmir") &&
					cart[id] && !bigOrder[id]
			})
			if len(want) == 0 {
				t.Fatal("oracle audience is empty; the rule would prove nothing")
			}
			assertSameSet(t, want, runIDs(t, pool, compileJSON(t, rule, ch)))
		})
	}
}

func TestRevokedNeverSelected(t *testing.T) {
	pool, ds := seededDB(t)
	f := newFacts(ds, oracleNow)
	rules := map[string]string{
		"everyone":      `{"or":[{"field":"language","op":"eq","value":"tr"},{"field":"language","op":"neq","value":"tr"}]}`,
		"not nowhere":   `{"not":{"field":"city","op":"eq","value":"Nowhere"}}`,
		"neq":           `{"field":"city","op":"neq","value":"Istanbul"}`,
		"not language":  `{"not":{"field":"language","op":"eq","value":"en"}}`,
		"no orders":     `{"not_exists":{"relation":"orders","within_days":365}}`,
		"not not every": `{"not":{"not":{"or":[{"field":"language","op":"eq","value":"tr"},{"field":"language","op":"eq","value":"en"}]}}}`,
	}
	for _, ch := range []string{"sms", "email"} {
		revoked := 0
		for _, ok := range f.granted[ch] {
			if !ok {
				revoked++
			}
		}
		if revoked < 100 {
			t.Fatalf("only %d revoked %s users in the dataset; the test would be vacuous", revoked, ch)
		}
		for name, js := range rules {
			t.Run(ch+"/"+name, func(t *testing.T) {
				got := runIDs(t, pool, compileJSON(t, js, Channel(ch)))
				for id := range got {
					if !f.granted[ch][id] {
						t.Fatalf("user %d has revoked %s consent but was selected", id, ch)
					}
				}
				if name == "everyone" {
					assertSameSet(t, f.selectUsers(ch, func(int64) bool { return true }), got)
				}
			})
		}
	}

	// Consent is per channel: revoked sms + granted email is email-only.
	var mixed int64
	for _, u := range ds.Users {
		if !f.granted["sms"][u.ID] && f.granted["email"][u.ID] {
			mixed = u.ID
			break
		}
	}
	if mixed == 0 {
		t.Fatal("dataset has no user with revoked sms and granted email")
	}
	every := rules["everyone"]
	if _, ok := runIDs(t, pool, compileJSON(t, every, ChannelSMS))[mixed]; ok {
		t.Errorf("user %d (sms revoked) selected for sms", mixed)
	}
	if _, ok := runIDs(t, pool, compileJSON(t, every, ChannelEmail))[mixed]; !ok {
		t.Errorf("user %d (email granted) missing from email audience", mixed)
	}
}

func TestTimeBoundary(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	now := testNow
	d30 := 30 * 24 * time.Hour
	for id := 1; id <= 6; id++ {
		must(t, pool, ctx, `INSERT INTO users (id, first_name, last_name, email, city, language, created_at)
			VALUES ($1, 'a', 'b', $2, 'Istanbul', 'tr', $3)`, id, "u"+string(rune('0'+id))+"@example.test", now.Add(-400*24*time.Hour))
		must(t, pool, ctx, `INSERT INTO channel_consents (user_id, channel, status, updated_at) VALUES ($1, 'sms', 'granted', $2)`, id, now)
	}
	cart := func(user int, at time.Time) {
		must(t, pool, ctx, `INSERT INTO cart_events (user_id, product_id, category, event_type, occurred_at) VALUES ($1, 'p', 'home', 'added', $2)`, user, at)
	}
	order := func(user int, at time.Time) {
		must(t, pool, ctx, `INSERT INTO orders (user_id, total, placed_at) VALUES ($1, 10, $2)`, user, at)
	}
	cart(1, now.Add(-d30))              // exactly at the cutoff: in
	cart(2, now.Add(-d30-time.Second))  // one second too old: out
	cart(3, now.Add(time.Second))       // in the future: out
	cart(4, now)                        // exactly now: in
	cart(5, now.Add(-24*time.Hour))     // in; blocked by an order at the cutoff
	order(5, now.Add(-d30))             //
	cart(6, now.Add(-24*time.Hour))     // in; order is one second too old to block
	order(6, now.Add(-d30-time.Second)) //

	exists := `{"exists":{"relation":"cart_events","within_days":30}}`
	both := `{"and":[` + exists + `,{"not_exists":{"relation":"orders","within_days":30}}]}`
	want := func(ids ...int64) idSet {
		s := idSet{}
		for _, id := range ids {
			s[id] = struct{}{}
		}
		return s
	}
	run := func(clk clock.Clock, js string) idSet {
		out, err := Compile(mustParse(t, js), ChannelSMS, clk)
		if err != nil {
			t.Fatal(err)
		}
		return runIDs(t, pool, out)
	}

	clk := clock.NewFake(now)
	assertSameSet(t, want(1, 4, 5, 6), run(clk, exists))
	assertSameSet(t, want(1, 4, 6), run(clk, both))

	clk.Advance(24 * time.Hour) // the window moves with the clock
	assertSameSet(t, want(3, 4, 5, 6), run(clk, exists))
	assertSameSet(t, want(3, 4, 5, 6), run(clk, both)) // user 5's order left the window
}

func must(t *testing.T, pool *pgxpool.Pool, ctx context.Context, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(ctx, sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

func TestInjectionCorpusOnRealDB(t *testing.T) {
	pool, _ := seededDB(t)
	ctx := context.Background()
	var usersBefore int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&usersBefore); err != nil {
		t.Fatal(err)
	}

	for _, c := range injectionCorpus {
		t.Run(c.Name, func(t *testing.T) {
			n, err := Parse([]byte(c.JSON))
			if err == nil {
				err = Validate(n)
			}
			if !c.WantValid {
				if err == nil {
					t.Fatal("hostile rule passed Parse and Validate")
				}
				return
			}
			if err != nil {
				t.Fatalf("legal data was rejected: %v", err)
			}
			for _, ch := range []Channel{ChannelSMS, ChannelEmail} {
				out, err := Compile(n, ch, clock.NewFake(oracleNow))
				if err != nil {
					t.Fatal(err)
				}
				got := runIDs(t, pool, out)
				if strings.Contains(c.Name, "payload") && len(got) != 0 {
					t.Fatalf("payload text matched %d users; it must be compared as a plain value", len(got))
				}
			}
		})
	}

	var usersAfter int
	var reg *string
	if err := pool.QueryRow(ctx, `SELECT count(*), to_regclass('users')::text FROM users`).Scan(&usersAfter, &reg); err != nil {
		t.Fatalf("users table is damaged: %v", err)
	}
	if usersAfter != usersBefore || reg == nil {
		t.Fatalf("users went from %d to %d rows (regclass %v)", usersBefore, usersAfter, reg)
	}
}
