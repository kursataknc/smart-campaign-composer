// Package metrics renders Prometheus text exposition by hand (no client
// library, ADR-0007 D8). Everything that can be derived from the database is,
// so an API-only process in a split deployment reports the same numbers as the
// worker; only the rate limiter wait and dropped stale results live in the
// worker's memory and appear only when a dispatcher runs in this process.
package metrics

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"smartcampaign/internal/clock"
	"smartcampaign/internal/dispatch"
	"smartcampaign/internal/provider"
	"smartcampaign/internal/queue"
)

var (
	channels         = []string{"sms", "email"}
	messageStatuses  = []string{"queued", "sending", "sent", "failed", "skipped"}
	campaignStatuses = []string{"draft", "approved", "sending", "completed", "cancelled"}
	// outcomes that mean the provider (or the network) did not simply accept.
	errorOutcomes = map[string]bool{"transient": true, "rate_limited": true, "permanent": true, "ambiguous": true,
		"timeout_ambiguous": true, "transport_ambiguous": true, "invalid_message": true, "error": true}
)

// New returns the /metrics handler. local reports the dispatcher's in-process
// counters; nil means no dispatcher runs in this process.
func New(pool *pgxpool.Pool, clk clock.Clock, local func() dispatch.Stats) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		var b strings.Builder
		if err := render(ctx, &b, pool, clk.Now(), local); err != nil {
			// A partial scrape would read as "no traffic"; fail it instead.
			http.Error(w, "metrics unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = w.Write([]byte(b.String()))
	})
}

type family struct {
	name, help, typ string
	samples         []string
}

func (f *family) add(value any, labels ...string) {
	var l string
	if len(labels) > 0 {
		parts := make([]string, 0, len(labels)/2)
		for i := 0; i+1 < len(labels); i += 2 {
			parts = append(parts, fmt.Sprintf(`%s="%s"`, labels[i], escape(labels[i+1])))
		}
		l = "{" + strings.Join(parts, ",") + "}"
	}
	f.samples = append(f.samples, fmt.Sprintf("%s%s %v", f.name, l, value))
}

func escape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s)
}

func (f *family) write(b *strings.Builder) {
	fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s %s\n", f.name, f.help, f.name, f.typ)
	for _, s := range f.samples {
		b.WriteString(s + "\n")
	}
}

func render(ctx context.Context, b *strings.Builder, pool *pgxpool.Pool, now time.Time, local func() dispatch.Stats) error {
	byStatus := map[[2]string]int{}
	if err := scan(ctx, pool, `SELECT channel::text, status::text, count(*) FROM messages GROUP BY 1, 2`, nil, func(a, s string, n int) { byStatus[[2]string{a, s}] = n }); err != nil {
		return err
	}
	depth := map[string]int{}
	if err := scan(ctx, pool, `SELECT channel::text, 'due', count(*) FROM messages WHERE status = 'queued' AND next_attempt_at <= $1 GROUP BY 1`, []any{now}, func(a, _ string, n int) { depth[a] = n }); err != nil {
		return err
	}
	attempts := map[[2]string]int{}
	if err := scan(ctx, pool, `SELECT m.channel::text, a.outcome, count(*) FROM message_attempts a JOIN messages m ON m.id = a.message_id GROUP BY 1, 2`, nil, func(a, o string, n int) { attempts[[2]string{a, o}] = n }); err != nil {
		return err
	}
	camps := map[string]int{}
	if err := scan(ctx, pool, `SELECT status::text, '', count(*) FROM campaigns GROUP BY 1`, nil, func(s, _ string, n int) { camps[s] = n }); err != nil {
		return err
	}
	var allSkipped int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM campaigns c WHERE c.status NOT IN ('draft', 'cancelled') AND (
			(EXISTS (SELECT 1 FROM messages m WHERE m.campaign_id = c.id)
			 AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.campaign_id = c.id AND m.status <> 'skipped')
			 AND NOT EXISTS (SELECT 1 FROM message_attempts a JOIN messages m ON m.id = a.message_id
			                 WHERE m.campaign_id = c.id AND a.outcome IN (`+queue.AmbiguousOutcomesSQL+`)))
			OR (NOT EXISTS (SELECT 1 FROM messages m WHERE m.campaign_id = c.id) AND c.skipped_over_limit > 0))`).Scan(&allSkipped); err != nil {
		return err
	}

	msgs := &family{name: "composer_messages", help: "Messages by channel and delivery status.", typ: "gauge"}
	qd := &family{name: "composer_queue_depth", help: "Queued messages that are due now, by channel.", typ: "gauge"}
	att := &family{name: "composer_message_attempts_total", help: "Recorded send attempts by channel and outcome.", typ: "counter"}
	perr := &family{name: "composer_provider_errors_total", help: "Attempts that were not an accepted send, by channel and outcome.", typ: "counter"}
	reclaim := &family{name: "composer_lease_reclaims_total", help: "Messages taken back from a crashed or stalled worker.", typ: "counter"}
	cs := &family{name: "composer_campaigns", help: "Campaigns by status.", typ: "gauge"}
	skipped := &family{name: "composer_campaigns_all_skipped", help: "Campaigns in which no message was delivered because every recipient was skipped.", typ: "gauge"}

	for _, ch := range channels {
		for _, st := range messageStatuses {
			msgs.add(byStatus[[2]string{ch, st}], "channel", ch, "status", st)
		}
		qd.add(depth[ch], "channel", ch)
	}
	keys := make([][2]string, 0, len(attempts))
	for k := range attempts {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i][0]+keys[i][1] < keys[j][0]+keys[j][1] })
	reclaimed := 0
	for _, k := range keys {
		switch {
		case k[1] == "lease_expired":
			reclaimed += attempts[k]
		default:
			att.add(attempts[k], "channel", k[0], "outcome", k[1])
			if errorOutcomes[k[1]] {
				perr.add(attempts[k], "channel", k[0], "outcome", k[1])
			}
		}
	}
	reclaim.add(reclaimed)
	for _, st := range campaignStatuses {
		cs.add(camps[st], "status", st)
	}
	skipped.add(allSkipped)

	fams := []*family{msgs, qd, att, perr, reclaim, cs, skipped}
	if local != nil {
		s := local()
		wait := &family{name: "composer_ratelimiter_wait_seconds_total", help: "Total time workers were told to wait for a rate-limit token (this process).", typ: "counter"}
		waits := &family{name: "composer_ratelimiter_waits_total", help: "Sends that had to wait for a rate-limit token (this process).", typ: "counter"}
		for _, ch := range channels {
			ls := s.Limiters[provider.Channel(ch)]
			wait.add(ls.Total.Seconds(), "channel", ch)
			waits.add(ls.Waits, "channel", ch)
		}
		stale := &family{name: "composer_stale_results_total", help: "Results dropped because the lease had been reclaimed (this process).", typ: "counter"}
		stale.add(s.StaleResults)
		fams = append(fams, wait, waits, stale)
	}
	for _, f := range fams {
		f.write(b)
	}
	return nil
}

func scan(ctx context.Context, pool *pgxpool.Pool, sql string, args []any, f func(a, b string, n int)) error {
	rows, err := pool.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var a, s string
		var n int
		if err := rows.Scan(&a, &s, &n); err != nil {
			return err
		}
		f(a, s, n)
	}
	return rows.Err()
}
