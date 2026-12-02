package segment

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"smartcampaign/internal/clock"
)

// Channel is the delivery channel the audience is selected for.
type Channel string

const (
	ChannelSMS   Channel = "sms"
	ChannelEmail Channel = "email"
)

// ErrUnknownChannel is returned for any channel other than sms or email. The
// consent filter needs a channel, so there is no "no channel" mode.
var ErrUnknownChannel = errors.New("unknown channel")

// Compiled is a parameterized query selecting user IDs. SQL contains only
// fixed text and $n placeholders; every value is in Args.
type Compiled struct {
	SQL  string
	Args []any
}

const consentClause = `EXISTS (SELECT 1 FROM channel_consents c WHERE c.user_id = u.id AND c.channel = $1::channel AND c.status = 'granted'::consent_status)`

var sqlOps = map[string]string{
	"eq": "=", "neq": "<>", "gt": ">", "gte": ">=", "lt": "<", "lte": "<=",
}

// Compile validates n and turns it into SQL for the given channel. "now" is
// read once from clk. The consent clause is added here, around the whole tree,
// and is not expressible in the DSL (CLAUDE.md hard rule 1).
func Compile(n Node, ch Channel, clk clock.Clock) (Compiled, error) {
	if ch != ChannelSMS && ch != ChannelEmail {
		return Compiled{}, fmt.Errorf("%w: %s", ErrUnknownChannel, echo(string(ch)))
	}
	if err := Validate(n); err != nil {
		return Compiled{}, err
	}
	b := &builder{args: []any{string(ch)}, now: clk.Now().UTC()}
	tree, err := b.node(n)
	if err != nil {
		return Compiled{}, err
	}
	return Compiled{
		SQL:  "SELECT u.id FROM users u WHERE (" + tree + ") AND " + consentClause + " ORDER BY u.id",
		Args: b.args,
	}, nil
}

type builder struct {
	args []any
	now  time.Time
}

// arg binds v and returns its placeholder, with an optional fixed type cast.
func (b *builder) arg(v any, cast string) string {
	b.args = append(b.args, v)
	s := "$" + strconv.Itoa(len(b.args))
	if cast != "" {
		s += "::" + cast
	}
	return s
}

func (b *builder) node(n Node) (string, error) {
	switch {
	case n.And != nil:
		return b.join(n.And, " AND ")
	case n.Or != nil:
		return b.join(n.Or, " OR ")
	case n.Not != nil:
		s, err := b.node(*n.Not)
		return "(NOT (" + s + "))", err
	case n.Exists != nil:
		return b.relation(*n.Exists, "EXISTS")
	case n.NotExists != nil:
		return b.relation(*n.NotExists, "NOT EXISTS")
	default:
		return b.cond(n.Cond, userFields, "u")
	}
}

func (b *builder) join(children []Node, sep string) (string, error) {
	parts := make([]string, len(children))
	for i, c := range children {
		s, err := b.node(c)
		if err != nil {
			return "", err
		}
		parts[i] = s
	}
	return "(" + strings.Join(parts, sep) + ")", nil
}

func (b *builder) relation(r Relation, kw string) (string, error) {
	spec, ok := relations[r.Relation]
	if !ok {
		return "", invalid("unknown relation %s", echo(r.Relation))
	}
	cutoff := b.now.Add(-time.Duration(r.WithinDays) * 24 * time.Hour)
	// Window is [now - N*24h, now], inclusive at both ends.
	preds := []string{
		"r.user_id = u.id",
		"r." + spec.TimeColumn + " >= " + b.arg(cutoff, ""),
		"r." + spec.TimeColumn + " <= " + b.arg(b.now, ""),
	}
	for _, c := range r.Where {
		p, err := b.cond(c, spec.Fields, "r")
		if err != nil {
			return "", err
		}
		preds = append(preds, p)
	}
	return kw + " (SELECT 1 FROM " + spec.Table + " r WHERE " + strings.Join(preds, " AND ") + ")", nil
}

func (b *builder) cond(c Cond, fields map[string]fieldSpec, alias string) (string, error) {
	spec, ok := fields[c.Field]
	if !ok {
		return "", invalid("unknown field %s", echo(c.Field))
	}
	col := alias + "." + spec.Column
	if c.Op == "in" {
		list, ok := c.Value.([]any)
		if !ok {
			return "", invalid("in needs a list")
		}
		vals := make([]string, len(list))
		for i, e := range list {
			s, ok := e.(string)
			if !ok {
				return "", invalid("in needs strings")
			}
			vals[i] = s
		}
		return col + " = ANY(" + b.arg(vals, "text[]") + ")", nil
	}
	op, ok := sqlOps[c.Op]
	if !ok {
		return "", invalid("unknown operator %s", echo(c.Op))
	}
	return col + " " + op + " " + b.arg(c.Value, spec.PGType), nil
}
