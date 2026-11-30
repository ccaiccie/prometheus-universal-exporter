package fetch

// NetDisplay renders a target of one of these types for logs and labels: as
// written, since it holds no credential, when it is a target at all.
func NetDisplay(what, target string, ports map[string]int, withRest bool) string {
	_, err := ParseNetTarget(what, target, ports, withRest)
	return ShownTarget(target, err)
}
