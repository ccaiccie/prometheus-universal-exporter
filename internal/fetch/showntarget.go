package fetch

import "strings"

// ShownTarget renders a target that holds no credentials for logs and
// labels: as written, or "<invalid target>" when err says it is not a target
// of its type.
func ShownTarget(target string, err error) string {
	if err != nil {
		return "<invalid target>"
	}
	return strings.TrimSpace(target)
}
