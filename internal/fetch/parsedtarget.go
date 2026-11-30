package fetch

import "github.com/eenchev/prometheus-universal-exporter/internal/model"

// TargetSyntax is how a request type reads its target when it needs nothing
// of the collector to do so. label returns the url label of a request of
// target, or why target is not a target of the type.
type TargetSyntax interface {
	Label(target string) (string, error)
}

// ParsedTarget gives a request type whose target S reads its CheckTarget,
// Label and Display, so that the type's requester embeds it rather than
// writing the three methods.
type ParsedTarget[S TargetSyntax] struct{}

// CheckTarget checks a collector's target: it is one when S reads it.
func (ParsedTarget[S]) CheckTarget(_ *model.Collector, target string, _ bool) error {
	var syntax S
	_, err := syntax.Label(target)
	return err
}

// Label is the url label of a request of target.
func (ParsedTarget[S]) Label(target string, _ *model.Collector, _ RequestOverrides) (string, error) {
	var syntax S
	return syntax.Label(target)
}

// Display renders a target for logs and labels: as written, since it holds
// no credentials, when it is a target at all.
func (ParsedTarget[S]) Display(target string) string {
	var syntax S
	_, err := syntax.Label(target)
	return ShownTarget(target, err)
}
