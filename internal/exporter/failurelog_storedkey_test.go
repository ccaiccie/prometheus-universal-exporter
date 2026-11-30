package exporter

// ruleFailureKey is the key of a rule's failure as a string, of the bytes
// the failure log writes to look for the rule (appendRuleFailureKey): what
// the log makes when it first remembers the failure, and what a scrape made
// to report every failure while it made the key itself. It is for the tests
// that name an entry.
func ruleFailureKey(key, metric, expression, items string) string {
	return string(appendRuleFailureKey(nil, key, metric, expression, items))
}
