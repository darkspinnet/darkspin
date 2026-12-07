package lua51

type staticAbilityRegistration struct {
	table     *staticTable
	tableName string
}

// AbilityHeadline carries the authored build-103 selector for one registered
// ability. An unresolved delegate must not be treated as the ability itself.
type AbilityHeadline struct {
	DisplayType uint8
	TableName   string
	Delegate    string
}

func AbilityHeadlines(chunk *Chunk) map[string]AbilityHeadline {
	registrations := make(map[string]staticAbilityRegistration)
	staticGlobals(chunk, registrations)
	headlines := make(map[string]AbilityHeadline, len(registrations))
	for ability, registration := range registrations {
		selector := registration.table.fields["primaryAttributeStat"]
		if selector.kind != StaticNumber || selector.number < 1 || selector.number > 17 ||
			selector.number != float64(uint8(selector.number)) {
			continue
		}
		delegate, isDelegateAuthored := registration.table.fields["primaryAttributeStatDelegate"]
		if isDelegateAuthored && delegate.kind != StaticString {
			continue
		}
		headlines[ability] = AbilityHeadline{
			DisplayType: uint8(selector.number), TableName: registration.tableName, Delegate: delegate.text,
		}
	}
	return headlines
}
