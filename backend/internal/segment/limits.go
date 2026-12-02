package segment

// Limits bound the work a hostile or confused rule can cause. They are
// enforced by Parse (size, token depth) and Validate (everything else).
const (
	MaxInputBytes  = 16 << 10 // raw JSON size
	MaxDepth       = 6        // node nesting, root = 1
	MaxNodes       = 40       // conditions, boolean nodes and relation blocks
	MaxWithinDays  = 365      // within_days is 1..MaxWithinDays
	MaxStringRunes = 64       // any string value
	MaxInValues    = 20       // entries of an "in" list
	MaxWhere       = 5        // where entries per relation
	MaxNumber      = 1e9      // |number| bound

	// maxTokenDepth bounds raw JSON bracket nesting before any struct decode.
	// A node nests one object per level and an and/or adds an array, plus the
	// relation/where wrappers, so twice MaxDepth plus slack covers every valid rule.
	maxTokenDepth = 2*MaxDepth + 4
)
