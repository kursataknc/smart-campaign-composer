package segment

// The allowlist. Everything the DSL may name lives here, and this table is the
// only place SQL identifiers come from: the compiler reads Column, Table, Alias
// and TimeColumn from it, and the JSON Schema is generated from it. Adding a
// field or relation means adding a row; nothing else in the package spells an
// identifier.

type valueType int

const (
	typeString valueType = iota
	typeNumber
	typeEnum
)

type fieldSpec struct {
	Column string
	Type   valueType
	Ops    []string
	Enum   []string // typeEnum only; Postgres enum values
	PGType string   // cast applied to the bound argument, "" for text
}

type relationSpec struct {
	Table      string
	TimeColumn string
	Fields     map[string]fieldSpec
}

var (
	opsString = []string{"eq", "neq", "in"}
	opsEnum   = []string{"eq", "neq"}
	opsNumber = []string{"gt", "gte", "lt", "lte"}
)

// userFields are the conditions allowed at the top level (table users).
var userFields = map[string]fieldSpec{
	"city":     {Column: "city", Type: typeString, Ops: opsString},
	"language": {Column: "language", Type: typeString, Ops: opsString},
}

// relations are the tables exists/not_exists may range over. Every relation
// is joined to users on user_id and windowed on TimeColumn.
var relations = map[string]relationSpec{
	"orders": {
		Table: "orders", TimeColumn: "placed_at",
		Fields: map[string]fieldSpec{
			"total": {Column: "total", Type: typeNumber, Ops: opsNumber, PGType: "numeric"},
		},
	},
	"cart_events": {
		Table: "cart_events", TimeColumn: "occurred_at",
		Fields: map[string]fieldSpec{
			"event_type": {Column: "event_type", Type: typeEnum, Ops: opsEnum,
				Enum: []string{"added", "removed"}, PGType: "cart_event_type"},
			"category": {Column: "category", Type: typeString, Ops: []string{"eq", "in"}},
		},
	},
}

func hasOp(ops []string, op string) bool {
	for _, o := range ops {
		if o == op {
			return true
		}
	}
	return false
}
