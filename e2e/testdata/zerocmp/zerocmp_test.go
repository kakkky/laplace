package zerocmp

import "testing"

type option int

const (
	second option = 1 << iota
	secondOptional
	minute
	hour
	dom
	month
	dow
	dowOptional
	descriptor
)

var places = []option{second, minute, hour, dom, month, dow}

// normalizeFields is reduced from robfig/cron. Its options&place > 0 is a
// comparison of 0 with an i64.and, which wazero miscompiles unless the
// compiler emits it differently. Whether the miscompiled form is emitted
// depends on the code around it, so keep the code as it is.
func normalizeFields(fields []string, options option) []string {
	optionals := 0
	if options&dowOptional > 0 {
		options |= dow
		optionals++
	}

	max := 0
	max = 6
	min := max - optionals

	if min < max && len(fields) == min {
		return nil
	}

	n := 0
	expandedFields := make([]string, len(places))
	for i, place := range places {
		if options&place > 0 {
			expandedFields[i] = fields[n]
			n++
		}
	}
	return expandedFields
}

func TestCompareWithZero(t *testing.T) {
	got := normalizeFields([]string{"*", "*", "*", "*", "*", "?"}, second|minute|hour|dom|month|dowOptional|descriptor)
	if got[0] != "*" || got[5] != "?" {
		t.Fatalf("normalizeFields = %q, want [* * * * * ?]", got)
	}
}
