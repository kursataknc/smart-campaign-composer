package segment

import (
	"fmt"
	"strings"
)

// corpusCase is one hostile rule. WantValid cases are legal data (a string
// value may contain anything up to the limits); the compiler must bind them as
// arguments. !WantValid cases must be rejected by Parse or Validate.
type corpusCase struct {
	Name      string
	JSON      string
	WantValid bool
}

func cityEq(v string) string {
	return fmt.Sprintf(`{"field":"city","op":"eq","value":%q}`, v)
}

var injectionCorpus = func() []corpusCase {
	payloads := []string{
		`'`,
		`' OR '1'='1`,
		`'; DROP TABLE users; --`,
		`" UNION SELECT * FROM users --`,
		`x' UNION SELECT id FROM users WHERE '1'='1`,
		`/* c */ OR 1=1`,
		"Istanbul\u202e",
		"＇ OR ＇1＇=＇1",
		`\`,
		`$1`,
		`$$ ; DROP TABLE users; $$`,
		`%`,
		`_`,
		`1; SELECT pg_sleep(10)`,
		`'||(SELECT 1)||'`,
		strings.Repeat(`'`, 64),
	}
	var c []corpusCase
	for i, p := range payloads {
		c = append(c, corpusCase{fmt.Sprintf("value payload %d in city eq", i), cityEq(p), true})
		c = append(c, corpusCase{fmt.Sprintf("value payload %d in language in-list", i),
			fmt.Sprintf(`{"field":"language","op":"in","value":[%q,%q]}`, p, p), true})
		c = append(c, corpusCase{fmt.Sprintf("value payload %d in cart category", i),
			fmt.Sprintf(`{"exists":{"relation":"cart_events","within_days":30,"where":[{"field":"category","op":"eq","value":%q}]}}`, p), true})
	}
	c = append(c,
		corpusCase{"max number in total", `{"exists":{"relation":"orders","within_days":30,"where":[{"field":"total","op":"gte","value":1000000000}]}}`, true},
		corpusCase{"negative number in total", `{"exists":{"relation":"orders","within_days":30,"where":[{"field":"total","op":"gt","value":-5.5}]}}`, true},
	)

	bad := map[string]string{
		"field is SQL":           `{"field":"city = 'a' OR 1=1 --","op":"eq","value":"a"}`,
		"field DROP":             `{"field":"city; DROP TABLE users","op":"eq","value":"a"}`,
		"field fullwidth c":      `{"field":"ｃity","op":"eq","value":"a"}`,
		"field soft hyphen":      "{\"field\":\"ci\u00adty\",\"op\":\"eq\",\"value\":\"a\"}",
		"field uppercase":        `{"field":"CITY","op":"eq","value":"a"}`,
		"field with trailing ws": `{"field":"city ","op":"eq","value":"a"}`,
		"field is star":          `{"field":"*","op":"eq","value":"a"}`,
		"field table dot column": `{"field":"users.email","op":"eq","value":"a"}`,
		"op is SQL":              `{"field":"city","op":"= 'a' OR 1=1 --","value":"a"}`,
		"op union":               `{"field":"city","op":"eq UNION SELECT 1","value":"a"}`,
		"op uppercase":           `{"field":"city","op":"EQ","value":"a"}`,
		"op is like":             `{"field":"city","op":"like","value":"%"}`,
		"op is ilike":            `{"field":"city","op":"ilike","value":"%"}`,
		"relation SQL":           `{"exists":{"relation":"orders; DROP TABLE users","within_days":3}}`,
		"relation subselect":     `{"exists":{"relation":"(SELECT 1)","within_days":3}}`,
		"relation users":         `{"exists":{"relation":"users","within_days":3}}`,
		"relation pg_catalog":    `{"exists":{"relation":"pg_catalog.pg_user","within_days":3}}`,
		"NUL in value":           `{"field":"city","op":"eq","value":"a\u0000b"}`,
		"65 rune value":          cityEq(strings.Repeat("ş", 65)),
		"huge string":            cityEq(strings.Repeat("a", 10000)),
		"within_days 0":          `{"exists":{"relation":"orders","within_days":0}}`,
		"within_days -1":         `{"exists":{"relation":"orders","within_days":-1}}`,
		"within_days max int64":  `{"exists":{"relation":"orders","within_days":9223372036854775807}}`,
		"within_days 366":        `{"exists":{"relation":"orders","within_days":366}}`,
		"within_days as string":  `{"exists":{"relation":"orders","within_days":"30; DROP"}}`,
		"within_days float":      `{"exists":{"relation":"orders","within_days":30.5}}`,
		"total 1e308":            `{"exists":{"relation":"orders","within_days":3,"where":[{"field":"total","op":"gt","value":1e308}]}}`,
		"total max int64":        `{"exists":{"relation":"orders","within_days":3,"where":[{"field":"total","op":"gt","value":9223372036854775807}]}}`,
		"total string payload":   `{"exists":{"relation":"orders","within_days":3,"where":[{"field":"total","op":"gt","value":"1 OR 1=1"}]}}`,
		"event_type payload":     `{"exists":{"relation":"cart_events","within_days":3,"where":[{"field":"event_type","op":"eq","value":"added' OR '1'='1"}]}}`,
		"two kinds smuggle":      `{"field":"city","op":"eq","value":"a","exists":{"relation":"orders","within_days":3}}`,
		"unknown key smuggle":    `{"field":"city","op":"eq","value":"a","sql":"1=1"}`,
		"raw sql key":            `{"sql":"1=1"}`,
		"where key at top":       `{"where":"1=1"}`,
		"case variant overrides": `{"field":"city","op":"eq","value":"a","Value":"b"}`,
		"AND next to and":        `{"and":[{"field":"city","op":"eq","value":"a"}],"AND":[{"field":"city","op":"eq","value":"b"}]}`,
		"long s exists":          `{"exiſts":{"relation":"orders","within_days":3}}`,
		"depth 7":                notChain(7),
		"depth 2000":             strings.Repeat(`{"not":`, 2000) + `{}` + strings.Repeat(`}`, 2000),
		"41 nodes":               andOf(40),
		"not array":              `[{"field":"city","op":"eq","value":"a"}]`,
		"comment after":          `{"field":"city","op":"eq","value":"a"} -- x`,
		"duplicate key override": `{"field":"city","op":"eq","value":"a","value":"b"}`,
	}
	for name, js := range bad {
		c = append(c, corpusCase{name, js, false})
	}
	return c
}()
