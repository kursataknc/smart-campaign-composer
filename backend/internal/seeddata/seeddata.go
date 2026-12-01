// Package seeddata generates a deterministic fake dataset (users, consents,
// orders, cart events). It is pure: no database, no wall clock. All timestamps
// are derived from Config.Now, so the same Config yields an identical Dataset.
package seeddata

import (
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"time"
	"unicode/utf8"
)

// Config controls Generate.
type Config struct {
	Users int
	Seed  int64
	Now   time.Time
}

type User struct {
	ID                         int64
	FirstName, LastName, Email string
	Phone                      *string
	City, Language             string
	CreatedAt                  time.Time
}

type Consent struct {
	UserID    int64
	Channel   string
	Status    string
	UpdatedAt time.Time
}

type Order struct {
	UserID   int64
	Total    float64
	PlacedAt time.Time
}

type CartEvent struct {
	UserID                         int64
	ProductID, Category, EventType string
	OccurredAt                     time.Time
}

type Dataset struct {
	Users      []User
	Consents   []Consent
	Orders     []Order
	CartEvents []CartEvent
}

const (
	day = 24 * time.Hour
	// phoneMul is prime and coprime to 1e9, so id -> phone digits is a bijection.
	phoneMul = 982451653
)

// Generate builds the dataset. See the Phase 1 plan for the pinned distributions.
func Generate(cfg Config) Dataset {
	rng := rand.New(rand.NewPCG(uint64(cfg.Seed), 0x9e3779b97f4a7c15))
	now := cfg.Now.UTC().Truncate(time.Second)
	ago := func(maxAge time.Duration) time.Time {
		return now.Add(-time.Duration(rng.Int64N(int64(maxAge/time.Second))) * time.Second)
	}

	ds := Dataset{Users: make([]User, 0, cfg.Users), Consents: make([]Consent, 0, 2*cfg.Users)}
	for i := 1; i <= cfg.Users; i++ {
		id := int64(i)

		first := firstNames[rng.IntN(len(firstNames))]
		if rng.IntN(100) < 3 {
			first = longName(rng)
		}
		last := lastNames[rng.IntN(len(lastNames))]
		language := "tr"
		if rng.IntN(100) >= 92 {
			language = "en"
		}
		smsGranted := rng.IntN(100) < 70
		emailGranted := rng.IntN(100) < 85
		// P(phone) = 0.70 + 0.30*(5/6) = 0.95; sms granted always has a phone.
		hasPhone := smsGranted || rng.IntN(6) < 5

		u := User{
			ID:        id,
			FirstName: first,
			LastName:  last,
			Email:     fmt.Sprintf("%s.%s%d@example.test", asciiFold(first), asciiFold(last), id),
			City:      pickCity(rng),
			Language:  language,
			CreatedAt: now.Add(-366 * day).Add(-time.Duration(rng.Int64N(int64(600*day/time.Second))) * time.Second),
		}
		if hasPhone {
			p := fmt.Sprintf("+905%09d", uint64(id)*phoneMul%1_000_000_000)
			u.Phone = &p
		}
		ds.Users = append(ds.Users, u)

		ds.Consents = append(ds.Consents,
			Consent{id, "sms", consentStatus(smsGranted), ago(365 * day)},
			Consent{id, "email", consentStatus(emailGranted), ago(365 * day)},
		)

		// Cart events: 60% of users, 1-4 'added' events in the last 90 days.
		hasCart := rng.IntN(100) < 60
		if hasCart {
			for n := 1 + rng.IntN(4); n > 0; n-- {
				ds.CartEvents = append(ds.CartEvents, CartEvent{
					UserID:     id,
					ProductID:  fmt.Sprintf("p-%04d", rng.IntN(2000)),
					Category:   categories[rng.IntN(len(categories))],
					EventType:  "added",
					OccurredAt: ago(90 * day),
				})
			}
		}

		// Orders: 25% of users have none; otherwise 1-6 over the last year.
		// About half of cart users (that have orders) also ordered in the last 30 days.
		noOrders := rng.IntN(100) < 25
		recentOrder := hasCart && rng.IntN(2) == 0
		if !noOrders {
			count := 1 + rng.IntN(6)
			for n := 0; n < count; n++ {
				placed := ago(365 * day)
				if n == 0 && recentOrder {
					placed = ago(30 * day)
				}
				ds.Orders = append(ds.Orders, Order{UserID: id, Total: orderTotal(rng), PlacedAt: placed})
			}
		}
	}
	return ds
}

func consentStatus(granted bool) string {
	if granted {
		return "granted"
	}
	return "revoked"
}

func pickCity(rng *rand.Rand) string {
	r := rng.IntN(100)
	for _, c := range cities {
		if r < c.weight {
			return c.name
		}
		r -= c.weight
	}
	return cities[0].name
}

func orderTotal(rng *rand.Rand) float64 {
	return math.Round((10+rng.Float64()*990)*100) / 100
}

// longName joins several first names until it has 20-30 runes (exact length is
// drawn at random), to exercise SMS/email length limits after rendering.
func longName(rng *rand.Rand) string {
	target := 20 + rng.IntN(11)
	var b strings.Builder
	for utf8.RuneCountInString(b.String()) < target {
		if b.Len() > 0 {
			b.WriteByte('-')
		}
		b.WriteString(firstNames[rng.IntN(len(firstNames))])
	}
	return string([]rune(b.String())[:target])
}

var foldReplacer = strings.NewReplacer(
	"ş", "s", "Ş", "s", "ğ", "g", "Ğ", "g", "ı", "i", "İ", "i",
	"ö", "o", "Ö", "o", "ü", "u", "Ü", "u", "ç", "c", "Ç", "c",
)

// asciiFold lowercases, folds Turkish letters to ASCII and drops anything that
// is not [a-z0-9]. Used only for the email local part.
func asciiFold(s string) string {
	s = strings.ToLower(foldReplacer.Replace(s))
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}
